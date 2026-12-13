package dialer

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Mode string

const (
	ModeAuto   Mode = "auto"
	ModeDirect Mode = "direct"
	ModeSOCKS5 Mode = "socks5"
)

type Config struct {
	Mode           Mode
	TSInterface    string
	UpstreamSOCKS5 string
	TailscaleDNS   string
	MagicDNSAll    bool
	DialTimeout    time.Duration
}

type Dialer struct {
	cfg            Config
	baseDialer     net.Dialer
	tsResolver     *net.Resolver
	dnsFailUntilNs atomic.Int64
}

func New(cfg Config) *Dialer {
	if cfg.Mode == "" {
		cfg.Mode = ModeAuto
	}
	if cfg.TSInterface == "" {
		cfg.TSInterface = "tailscale0"
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 15 * time.Second
	}

	d := &Dialer{
		cfg: cfg,
		baseDialer: net.Dialer{
			Timeout:   cfg.DialTimeout,
			KeepAlive: 30 * time.Second,
		},
	}

	if cfg.TailscaleDNS != "" {
		dnsAddr := cfg.TailscaleDNS
		if !strings.Contains(dnsAddr, ":") {
			dnsAddr = net.JoinHostPort(dnsAddr, "53")
		}
		d.tsResolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				rd := net.Dialer{Timeout: 1500 * time.Millisecond}
				return rd.DialContext(ctx, network, dnsAddr)
			},
		}
	}

	return d
}

func (d *Dialer) IsTunUp() bool {
	iface, err := net.InterfaceByName(d.cfg.TSInterface)
	if err != nil {
		return false
	}
	return (iface.Flags & net.FlagUp) != 0
}

func (d *Dialer) EffectiveMode() string {
	switch d.cfg.Mode {
	case ModeDirect:
		return "direct"
	case ModeSOCKS5:
		return "socks5"
	default:
		if d.IsTunUp() {
			return "direct-tun"
		}
		if d.cfg.UpstreamSOCKS5 != "" {
			return "userspace-socks5"
		}
		return "direct-fallback"
	}
}

func (d *Dialer) useUpstreamSOCKS5() bool {
	switch d.cfg.Mode {
	case ModeSOCKS5:
		return d.cfg.UpstreamSOCKS5 != ""
	case ModeDirect:
		return false
	default:
		return !d.IsTunUp() && d.cfg.UpstreamSOCKS5 != ""
	}
}

func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if !strings.HasPrefix(network, "tcp") {
		return d.baseDialer.DialContext(ctx, network, addr)
	}

	if d.useUpstreamSOCKS5() {
		return d.dialViaSOCKS5(ctx, d.cfg.UpstreamSOCKS5, addr)
	}

	host, port, err := net.SplitHostPort(addr)
	if err == nil && net.ParseIP(host) == nil && d.shouldTryTailscaleDNS(host) {
		ips, resolveErr := d.resolveViaTailscaleDNS(ctx, host)
		if resolveErr == nil && len(ips) > 0 {
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := d.baseDialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		}
	}

	return d.baseDialer.DialContext(ctx, network, addr)
}

func (d *Dialer) shouldTryTailscaleDNS(host string) bool {
	if d.tsResolver == nil {
		return false
	}
	if strings.HasSuffix(strings.ToLower(host), ".ts.net") || !strings.Contains(host, ".") {
		return true
	}
	if !d.cfg.MagicDNSAll {
		return false
	}
	return time.Now().UnixNano() >= d.dnsFailUntilNs.Load()
}

func (d *Dialer) resolveViaTailscaleDNS(ctx context.Context, host string) ([]string, error) {
	rCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	ips, err := d.tsResolver.LookupHost(rCtx, host)
	if err != nil {
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound {
			d.dnsFailUntilNs.Store(time.Now().Add(15 * time.Second).UnixNano())
		}
		return nil, err
	}
	return ips, nil
}

func (d *Dialer) dialViaSOCKS5(ctx context.Context, proxyAddr, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return nil, fmt.Errorf("invalid target port %q", portStr)
	}

	conn, err := d.baseDialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("dial upstream socks5 %s: %w", proxyAddr, err)
	}

	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(d.cfg.DialTimeout)
	if dCtx, ok := ctx.Deadline(); ok && dCtx.Before(deadline) {
		deadline = dCtx
	}
	_ = conn.SetDeadline(deadline)

	// Method negotiation: VER=5, NMETHODS=1, METHOD=0 (No Auth)
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return nil, fmt.Errorf("socks5 greeting write: %w", err)
	}
	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return nil, fmt.Errorf("socks5 greeting read: %w", err)
	}
	if methodResp[0] != 0x05 || methodResp[1] != 0x00 {
		return nil, fmt.Errorf("socks5 upstream rejected no-auth method: %v", methodResp)
	}

	// Build CONNECT request
	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00)
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, fmt.Errorf("hostname too long: %d", len(host))
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(portNum))
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		return nil, fmt.Errorf("socks5 connect write: %w", err)
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, fmt.Errorf("socks5 connect reply read: %w", err)
	}
	if hdr[0] != 0x05 || hdr[1] != 0x00 {
		return nil, fmt.Errorf("socks5 upstream connect failed with code 0x%02x", hdr[1])
	}

	// Consume BND.ADDR + BND.PORT
	var addrLen int
	switch hdr[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return nil, fmt.Errorf("socks5 reply domain len: %w", err)
		}
		addrLen = int(l[0])
	default:
		return nil, fmt.Errorf("socks5 unknown reply atyp 0x%02x", hdr[3])
	}
	rest := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return nil, fmt.Errorf("socks5 reply bound addr: %w", err)
	}

	_ = conn.SetDeadline(time.Time{})
	success = true
	return conn, nil
}
