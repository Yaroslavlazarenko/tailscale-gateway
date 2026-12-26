package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"tailscale-gateway/internal/auth"
	"tailscale-gateway/internal/dialer"
	"tailscale-gateway/internal/forward"
	"tailscale-gateway/internal/proxy"
	"tailscale-gateway/internal/stats"
)

const version = "1.0.0"

func envOrDefault(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return def
}

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func runHealthcheck(statusListen string) int {
	host, port, err := net.SplitHostPort(statusListen)
	if err != nil {
		port = "9090"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://%s/health", net.JoinHostPort(host, port)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck unexpected status: %d\n", resp.StatusCode)
		return 1
	}
	return 0
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "run HTTP healthcheck against local status server and exit")
	showVersion := flag.Bool("version", false, "print gateway version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	statusListen := envOrDefault("STATUS_LISTEN", "127.0.0.1:9090")
	if *healthcheck {
		os.Exit(runHealthcheck(statusListen))
	}

	socks5Listen := envOrDefault("SOCKS5_LISTEN", "0.0.0.0:1080")
	httpListen := envOrDefault("HTTP_LISTEN", "0.0.0.0:8080")
	routingMode := dialer.Mode(strings.ToLower(envOrDefault("ROUTING_MODE", "auto")))
	tsInterface := envOrDefault("TS_INTERFACE", "tailscale0")
	upstreamSOCKS5 := envOrDefault("UPSTREAM_SOCKS5", "127.0.0.1:1055")
	tailscaleDNS := envOrDefault("TAILSCALE_DNS", "100.100.100.100:53")
	magicDNSAll := envBool("MAGICDNS_ALL", false)
	verbose := envBool("VERBOSE", true)

	creds := auth.Credentials{
		Username: envOrDefault("PROXY_USER", ""),
		Password: envOrDefault("PROXY_PASSWORD", ""),
	}

	d := dialer.New(dialer.Config{
		Mode:           routingMode,
		TSInterface:    tsInterface,
		UpstreamSOCKS5: upstreamSOCKS5,
		TailscaleDNS:   tailscaleDNS,
		MagicDNSAll:    magicDNSAll,
		DialTimeout:    20 * time.Second,
	})

	tracker := stats.NewTracker()
	tracker.Version = version
	tracker.ModeProvider = d.EffectiveMode
	tracker.TunUpProvider = d.IsTunUp
	tracker.AuthEnabled = creds.Enabled()
	tracker.UpstreamSOCKS5 = upstreamSOCKS5

	var closers []func()
	var startStatusServer func()

	// 1. Status & Health listener (bind early, start serving after routes/listeners are registered)
	if statusListen != "" && statusListen != "disabled" {
		statusLn, err := net.Listen("tcp", statusListen)
		if err != nil {
			log.Fatalf("failed to listen status on %s: %v", statusListen, err)
		}
		statusSrv := &http.Server{
			Handler:           tracker.Handler(),
			ReadHeaderTimeout: 5 * time.Second,
		}
		startStatusServer = func() {
			go func() {
				if err := statusSrv.Serve(statusLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Printf("status server error: %v", err)
				}
			}()
		}
		closers = append(closers, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = statusSrv.Shutdown(ctx)
		})
		tracker.Listeners["status"] = statusListen
		log.Printf("Status/Health server listening on %s", statusListen)
	}

	// 2. SOCKS5 proxy server
	if socks5Listen != "" && socks5Listen != "disabled" {
		socksLn, err := net.Listen("tcp", socks5Listen)
		if err != nil {
			log.Fatalf("failed to listen SOCKS5 on %s: %v", socks5Listen, err)
		}
		socksSrv := &proxy.SOCKS5Server{
			Creds:   creds,
			Dial:    d.DialContext,
			Tracker: tracker,
			Verbose: verbose,
		}
		go func() {
			if err := socksSrv.Serve(socksLn); err != nil {
				log.Printf("SOCKS5 server error: %v", err)
			}
		}()
		closers = append(closers, func() { _ = socksLn.Close() })
		tracker.Listeners["socks5"] = socks5Listen
		log.Printf("SOCKS5 proxy listening on %s (auth=%v)", socks5Listen, creds.Enabled())
	}

	// 3. HTTP / HTTPS CONNECT proxy server
	if httpListen != "" && httpListen != "disabled" {
		httpLn, err := net.Listen("tcp", httpListen)
		if err != nil {
			log.Fatalf("failed to listen HTTP proxy on %s: %v", httpListen, err)
		}
		httpProxy := proxy.NewHTTPProxyServer(creds, d.DialContext, tracker, verbose)
		httpSrv := &http.Server{
			Handler:           httpProxy,
			ReadHeaderTimeout: 15 * time.Second,
		}
		go func() {
			if err := httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("HTTP proxy error: %v", err)
			}
		}()
		closers = append(closers, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(ctx)
		})
		tracker.Listeners["http"] = httpListen
		log.Printf("HTTP/HTTPS proxy listening on %s (auth=%v)", httpListen, creds.Enabled())
	}

	// 4. TCP Port Forwarding rules
	rules, err := forward.ParseRules(envOrDefault("PORT_FORWARDS", ""))
	if err != nil {
		log.Fatalf("invalid PORT_FORWARDS: %v", err)
	}
	for _, rule := range rules {
		ln, err := forward.StartRule(rule, d.DialContext, tracker, verbose)
		if err != nil {
			log.Fatalf("failed to start forward %s -> %s: %v", rule.Listen, rule.Target, err)
		}
		r := rule
		closers = append(closers, func() { _ = ln.Close() })
		tracker.ForwardRules = append(tracker.ForwardRules, stats.ForwardRuleInfo{
			Listen: r.Listen,
			Target: r.Target,
		})
		log.Printf("TCP forward listening on %s -> %s", r.Listen, r.Target)
	}

	if startStatusServer != nil {
		startStatusServer()
	}

	log.Printf("Tailscale Gateway v%s started (routing_mode=%s, tun_up=%v, upstream_socks5=%s)",
		version, d.EffectiveMode(), d.IsTunUp(), upstreamSOCKS5)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("Received signal %s, shutting down...", sig)
	for _, fn := range closers {
		fn()
	}
}
