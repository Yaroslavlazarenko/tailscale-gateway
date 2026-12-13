package forward

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"tailscale-gateway/internal/proxy"
	"tailscale-gateway/internal/stats"
)

type Rule struct {
	Listen string
	Target string
}

func ParseRules(spec string) ([]Rule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}

	rawItems := strings.FieldsFunc(spec, func(r rune) bool {
		return r == ',' || r == ';'
	})

	rules := make([]Rule, 0, len(rawItems))
	for _, item := range rawItems {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		parts := strings.SplitN(item, "->", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid forward rule %q (expected [host]:port->target:port)", item)
		}
		listen := strings.TrimSpace(parts[0])
		target := strings.TrimSpace(parts[1])

		if port, err := strconv.Atoi(listen); err == nil && port > 0 && port <= 65535 {
			listen = fmt.Sprintf("0.0.0.0:%d", port)
		} else if strings.HasPrefix(listen, ":") {
			listen = "0.0.0.0" + listen
		}

		if _, _, err := net.SplitHostPort(listen); err != nil {
			return nil, fmt.Errorf("invalid listen address %q in rule %q: %w", listen, item, err)
		}
		if _, _, err := net.SplitHostPort(target); err != nil {
			return nil, fmt.Errorf("invalid target address %q in rule %q: %w", target, item, err)
		}

		rules = append(rules, Rule{Listen: listen, Target: target})
	}

	return rules, nil
}

func StartRule(rule Rule, dial proxy.DialFunc, tracker *stats.Tracker, verbose bool) (net.Listener, error) {
	ln, err := net.Listen("tcp", rule.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", rule.Listen, err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				log.Printf("[forward %s] accept error: %v", rule.Listen, err)
				return
			}
			go handleForward(conn, rule.Target, dial, tracker, verbose)
		}
	}()

	return ln, nil
}

func handleForward(clientConn net.Conn, target string, dial proxy.DialFunc, tracker *stats.Tracker, verbose bool) {
	done := func() {}
	if tracker != nil {
		done = tracker.IncForward()
	}
	defer done()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	targetConn, err := dial(ctx, "tcp", target)
	cancel()
	if err != nil {
		if tracker != nil {
			tracker.IncDialError()
		}
		if verbose {
			log.Printf("[forward] %s -> %s failed: %v", clientConn.RemoteAddr(), target, err)
		}
		_ = clientConn.Close()
		return
	}

	if verbose {
		log.Printf("[forward] %s -> %s", clientConn.RemoteAddr(), target)
	}
	proxy.Relay(clientConn, targetConn, tracker)
}
