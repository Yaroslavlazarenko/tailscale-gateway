package dialer

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"tailscale-gateway/internal/auth"
	"tailscale-gateway/internal/proxy"
)

func TestDialViaSOCKS5(t *testing.T) {
	// Echo backend
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Mock upstream tailscaled SOCKS5 server (no-auth)
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks: %v", err)
	}
	defer socksLn.Close()
	srv := &proxy.SOCKS5Server{
		Creds: auth.Credentials{},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var nd net.Dialer
			return nd.DialContext(ctx, network, addr)
		},
	}
	go func() { _ = srv.Serve(socksLn) }()

	d := New(Config{
		Mode:           ModeSOCKS5,
		UpstreamSOCKS5: socksLn.Addr().String(),
		DialTimeout:    5 * time.Second,
	})
	if d.EffectiveMode() != "socks5" {
		t.Fatalf("expected socks5 mode, got %s", d.EffectiveMode())
	}

	conn, err := d.DialContext(context.Background(), "tcp", echoLn.Addr().String())
	if err != nil {
		t.Fatalf("DialContext via SOCKS5 failed: %v", err)
	}
	defer conn.Close()

	_, _ = conn.Write([]byte("upstream-ok"))
	buf := make([]byte, len("upstream-ok"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != "upstream-ok" {
		t.Fatalf("unexpected echo: %q", string(buf))
	}
}
