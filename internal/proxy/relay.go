package proxy

import (
	"io"
	"net"
	"sync"

	"tailscale-gateway/internal/stats"
)

type closeWriter interface {
	CloseWrite() error
}

func Relay(clientConn, targetConn net.Conn, tracker *stats.Tracker) {
	defer clientConn.Close()
	defer targetConn.Close()

	var wg sync.WaitGroup
	wg.Add(2)

	// client -> target (tx)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(targetConn, clientConn)
		if tracker != nil {
			tracker.AddTx(n)
		}
		if cw, ok := targetConn.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
	}()

	// target -> client (rx)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(clientConn, targetConn)
		if tracker != nil {
			tracker.AddRx(n)
		}
		if cw, ok := clientConn.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
	}()

	wg.Wait()
}
