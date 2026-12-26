package proxy

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"tailscale-gateway/internal/auth"
	"tailscale-gateway/internal/stats"
)

type HTTPProxyServer struct {
	Creds     auth.Credentials
	Dial      DialFunc
	Tracker   *stats.Tracker
	Verbose   bool
	transport *http.Transport
}

func NewHTTPProxyServer(creds auth.Credentials, dial DialFunc, tracker *stats.Tracker, verbose bool) *HTTPProxyServer {
	return &HTTPProxyServer{
		Creds:   creds,
		Dial:    dial,
		Tracker: tracker,
		Verbose: verbose,
		transport: &http.Transport{
			DialContext:           dial,
			ForceAttemptHTTP2:     false,
			MaxIdleConns:          128,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}
}

func (h *HTTPProxyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	done := func() {}
	if h.Tracker != nil {
		done = h.Tracker.IncHTTP()
	}
	defer done()

	if !h.Creds.VerifyHTTPProxyAuth(r) {
		if h.Tracker != nil {
			h.Tracker.IncAuthFailure()
		}
		w.Header().Set("Proxy-Authenticate", `Basic realm="tailscale-gateway"`)
		http.Error(w, "Proxy authentication required", http.StatusProxyAuthRequired)
		return
	}

	if r.Method == http.MethodConnect {
		h.handleConnect(w, r)
		return
	}
	h.handlePlainHTTP(w, r)
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

func (h *HTTPProxyServer) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if target == "" {
		target = r.URL.Host
	}
	if target == "" {
		http.Error(w, "Missing target host", http.StatusBadRequest)
		return
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		host := strings.TrimPrefix(strings.TrimSuffix(target, "]"), "[")
		target = net.JoinHostPort(host, "443")
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	targetConn, err := h.Dial(ctx, "tcp", target)
	cancel()
	if err != nil {
		if h.Tracker != nil {
			h.Tracker.IncDialError()
		}
		if h.Verbose {
			log.Printf("[http-connect] dial %s failed: %v", target, err)
		}
		http.Error(w, "Bad Gateway: "+err.Error(), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = targetConn.Close()
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		_ = targetConn.Close()
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = clientConn.Close()
		_ = targetConn.Close()
		return
	}

	var wrapped net.Conn = clientConn
	if brw != nil && brw.Reader.Buffered() > 0 {
		wrapped = &bufferedConn{Conn: clientConn, r: brw.Reader}
	}

	if h.Verbose {
		log.Printf("[http-connect] %s -> %s", clientConn.RemoteAddr(), target)
	}
	Relay(wrapped, targetConn, h.Tracker)
}

var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

func (h *HTTPProxyServer) handlePlainHTTP(w http.ResponseWriter, r *http.Request) {
	outReq := r.Clone(r.Context())
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = r.Host
	}
	if outReq.URL.Host == "" {
		http.Error(w, "Missing target host", http.StatusBadRequest)
		return
	}
	outReq.RequestURI = ""

	if connHeader := outReq.Header.Get("Connection"); connHeader != "" {
		for _, field := range strings.Split(connHeader, ",") {
			if f := strings.TrimSpace(field); f != "" {
				outReq.Header.Del(f)
			}
		}
	}
	for _, hdr := range hopByHopHeaders {
		outReq.Header.Del(hdr)
	}

	if h.Verbose {
		log.Printf("[http] %s -> %s %s", r.RemoteAddr, outReq.Method, outReq.URL.String())
	}

	resp, err := h.transport.RoundTrip(outReq)
	if err != nil {
		if h.Tracker != nil {
			h.Tracker.IncDialError()
		}
		http.Error(w, "Bad Gateway: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for _, hdr := range hopByHopHeaders {
		resp.Header.Del(hdr)
	}
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	n, _ := io.Copy(w, resp.Body)
	if h.Tracker != nil {
		h.Tracker.AddRx(n)
	}
}
