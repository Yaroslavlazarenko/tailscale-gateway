package proxy

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"tailscale-gateway/internal/auth"
	"tailscale-gateway/internal/stats"
)

func startEchoServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestSOCKS5AuthAndConnect(t *testing.T) {
	echoAddr, stopEcho := startEchoServer(t)
	defer stopEcho()

	tracker := stats.NewTracker()
	srv := &SOCKS5Server{
		Creds: auth.Credentials{Username: "alice", Password: "secret"},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		Tracker: tracker,
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	defer ln.Close()
	go func() { _ = srv.Serve(ln) }()

	// 1. Wrong password must fail
	connBad, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer connBad.Close()
	_, _ = connBad.Write([]byte{0x05, 0x01, 0x02})
	var mResp [2]byte
	if _, err := io.ReadFull(connBad, mResp[:]); err != nil || mResp != [2]byte{0x05, 0x02} {
		t.Fatalf("unexpected method reply: %v %v", mResp, err)
	}
	_, _ = connBad.Write([]byte{0x01, 5, 'a', 'l', 'i', 'c', 'e', 5, 'w', 'r', 'o', 'n', 'g'})
	var aResp [2]byte
	if _, err := io.ReadFull(connBad, aResp[:]); err != nil || aResp[1] == 0x00 {
		t.Fatalf("expected auth failure, got: %v %v", aResp, err)
	}

	// 2. Valid auth + CONNECT + echo roundtrip
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	if _, err := io.ReadFull(conn, mResp[:]); err != nil || mResp != [2]byte{0x05, 0x02} {
		t.Fatalf("unexpected method reply: %v %v", mResp, err)
	}
	_, _ = conn.Write([]byte{0x01, 5, 'a', 'l', 'i', 'c', 'e', 6, 's', 'e', 'c', 'r', 'e', 't'})
	if _, err := io.ReadFull(conn, aResp[:]); err != nil || aResp != [2]byte{0x01, 0x00} {
		t.Fatalf("expected auth ok, got: %v %v", aResp, err)
	}

	host, portStr, _ := net.SplitHostPort(echoAddr)
	port, _ := strconv.Atoi(portStr)
	ip := net.ParseIP(host).To4()
	req := []byte{0x05, 0x01, 0x00, 0x01, ip[0], ip[1], ip[2], ip[3], byte(port >> 8), byte(port)}
	_, _ = conn.Write(req)

	var rep [10]byte
	if _, err := io.ReadFull(conn, rep[:]); err != nil || rep[1] != 0x00 {
		t.Fatalf("connect failed: %v %v", rep, err)
	}

	msg := "hello-tailscale-socks5"
	_, _ = conn.Write([]byte(msg))
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != msg {
		t.Fatalf("echo mismatch: got %q, want %q", string(buf), msg)
	}
}

func TestHTTPProxyPlainAndConnect(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "ok-from-backend")
	}))
	defer backend.Close()

	echoAddr, stopEcho := startEchoServer(t)
	defer stopEcho()

	tracker := stats.NewTracker()
	hp := NewHTTPProxyServer(
		auth.Credentials{Username: "u", Password: "p"},
		func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		tracker,
		false,
	)

	proxySrv := httptest.NewServer(hp)
	defer proxySrv.Close()

	// 1. Unauthenticated request must return 407
	pURLUnauth, _ := url.Parse(proxySrv.URL)
	clientUnauth := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pURLUnauth)}}
	resp, err := clientUnauth.Get(backend.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("expected 407, got %d", resp.StatusCode)
	}

	// 2. Authenticated plain HTTP GET
	pURLAuth, _ := url.Parse(proxySrv.URL)
	pURLAuth.User = url.UserPassword("u", "p")
	clientAuth := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pURLAuth)}}
	resp2, err := clientAuth.Get(backend.URL)
	if err != nil {
		t.Fatalf("plain GET via proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || string(body) != "ok-from-backend" {
		t.Fatalf("unexpected response: %d %q", resp2.StatusCode, string(body))
	}

	// 3. Authenticated CONNECT tunnel
	rawConn, err := net.Dial("tcp", pURLAuth.Host)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer rawConn.Close()
	connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic dTpw\r\n\r\n", echoAddr, echoAddr)
	_, _ = rawConn.Write([]byte(connectReq))
	br := bufio.NewReader(rawConn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "200") {
		t.Fatalf("CONNECT failed: %q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read headers: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	_, _ = rawConn.Write([]byte("ping"))
	var pong [4]byte
	if _, err := io.ReadFull(br, pong[:]); err != nil || string(pong[:]) != "ping" {
		t.Fatalf("tunnel echo failed: %q err=%v", string(pong[:]), err)
	}
	_ = binary.BigEndian
}
