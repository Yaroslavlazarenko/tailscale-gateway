package proxy

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tailscale-gateway/internal/auth"
	"tailscale-gateway/internal/stats"
)

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type SOCKS5Server struct {
	Creds   auth.Credentials
	Dial    DialFunc
	Tracker *stats.Tracker
	Verbose bool
}

func (s *SOCKS5Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.handleConn(conn)
	}
}

func (s *SOCKS5Server) handleConn(conn net.Conn) {
	done := func() {}
	if s.Tracker != nil {
		done = s.Tracker.IncSocks()
	}
	defer done()

	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	// 1. Method negotiation
	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		_ = conn.Close()
		return
	}
	if hdr[0] != 0x05 {
		_ = conn.Close()
		return
	}
	nMethods := int(hdr[1])
	methods := make([]byte, nMethods)
	if nMethods > 0 {
		if _, err := io.ReadFull(conn, methods); err != nil {
			_ = conn.Close()
			return
		}
	}

	requireAuth := s.Creds.Enabled()
	wantMethod := byte(0x00)
	if requireAuth {
		wantMethod = 0x02
	}

	hasMethod := false
	for _, m := range methods {
		if m == wantMethod {
			hasMethod = true
			break
		}
	}
	if !hasMethod {
		_, _ = conn.Write([]byte{0x05, 0xFF})
		_ = conn.Close()
		return
	}

	if _, err := conn.Write([]byte{0x05, wantMethod}); err != nil {
		_ = conn.Close()
		return
	}

	// 2. Username/Password subnegotiation (RFC 1929)
	if requireAuth {
		var authHdr [2]byte
		if _, err := io.ReadFull(conn, authHdr[:]); err != nil {
			_ = conn.Close()
			return
		}
		if authHdr[0] != 0x01 {
			_, _ = conn.Write([]byte{0x01, 0x01})
			_ = conn.Close()
			return
		}
		uname := make([]byte, int(authHdr[1]))
		if _, err := io.ReadFull(conn, uname); err != nil {
			_ = conn.Close()
			return
		}
		var plen [1]byte
		if _, err := io.ReadFull(conn, plen[:]); err != nil {
			_ = conn.Close()
			return
		}
		passwd := make([]byte, int(plen[0]))
		if _, err := io.ReadFull(conn, passwd); err != nil {
			_ = conn.Close()
			return
		}

		if !s.Creds.Verify(string(uname), string(passwd)) {
			if s.Tracker != nil {
				s.Tracker.IncAuthFailure()
			}
			_, _ = conn.Write([]byte{0x01, 0x01})
			_ = conn.Close()
			return
		}
		if _, err := conn.Write([]byte{0x01, 0x00}); err != nil {
			_ = conn.Close()
			return
		}
	}

	// 3. Request
	var reqHdr [4]byte
	if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
		_ = conn.Close()
		return
	}
	if reqHdr[0] != 0x05 {
		_ = conn.Close()
		return
	}
	cmd := reqHdr[1]
	atyp := reqHdr[3]

	var host string
	switch atyp {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			_ = conn.Close()
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			_ = conn.Close()
			return
		}
		domain := make([]byte, int(l[0]))
		if _, err := io.ReadFull(conn, domain); err != nil {
			_ = conn.Close()
			return
		}
		host = string(domain)
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			_ = conn.Close()
			return
		}
		host = net.IP(ip[:]).String()
	default:
		s.sendReply(conn, 0x08, nil)
		_ = conn.Close()
		return
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
		_ = conn.Close()
		return
	}
	port := binary.BigEndian.Uint16(portBuf[:])

	if cmd != 0x01 {
		s.sendReply(conn, 0x07, nil)
		_ = conn.Close()
		return
	}

	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	targetConn, err := s.Dial(ctx, "tcp", target)
	cancel()
	if err != nil {
		if s.Tracker != nil {
			s.Tracker.IncDialError()
		}
		if s.Verbose {
			log.Printf("[socks5] dial %s failed: %v", target, err)
		}
		s.sendReply(conn, mapDialErrorToSOCKS5(err), nil)
		_ = conn.Close()
		return
	}

	s.sendReply(conn, 0x00, targetConn.LocalAddr())
	_ = conn.SetDeadline(time.Time{})

	if s.Verbose {
		log.Printf("[socks5] %s -> %s", conn.RemoteAddr(), target)
	}
	Relay(conn, targetConn, s.Tracker)
}

func (s *SOCKS5Server) sendReply(conn net.Conn, rep byte, localAddr net.Addr) {
	reply := make([]byte, 0, 22)
	reply = append(reply, 0x05, rep, 0x00)

	var ip net.IP
	var port int
	if tcpAddr, ok := localAddr.(*net.TCPAddr); ok && tcpAddr != nil {
		ip = tcpAddr.IP
		port = tcpAddr.Port
	}

	if ip4 := ip.To4(); ip4 != nil {
		reply = append(reply, 0x01)
		reply = append(reply, ip4...)
	} else if ip16 := ip.To16(); ip16 != nil {
		reply = append(reply, 0x04)
		reply = append(reply, ip16...)
	} else {
		reply = append(reply, 0x01, 0, 0, 0, 0)
	}

	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	reply = append(reply, portBuf[:]...)
	_, _ = conn.Write(reply)
}

func mapDialErrorToSOCKS5(err error) byte {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return 0x06
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return 0x05
	}
	if errors.Is(err, syscall.ENETUNREACH) {
		return 0x03
	}
	if errors.Is(err, syscall.EHOSTUNREACH) {
		return 0x04
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "refused"):
		return 0x05
	case strings.Contains(msg, "no such host"):
		return 0x04
	case strings.Contains(msg, "timeout"):
		return 0x06
	default:
		return 0x01
	}
}
