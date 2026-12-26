package stats

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"
)

type ForwardRuleInfo struct {
	Listen string `json:"listen"`
	Target string `json:"target"`
}

type Tracker struct {
	startedAt time.Time

	socksActive  atomic.Int64
	socksTotal   atomic.Int64
	httpActive   atomic.Int64
	httpTotal    atomic.Int64
	fwdActive    atomic.Int64
	fwdTotal     atomic.Int64
	bytesTx      atomic.Int64
	bytesRx      atomic.Int64
	dialErrors   atomic.Int64
	authFailures atomic.Int64

	ModeProvider   func() string
	TunUpProvider  func() bool
	Version        string
	Listeners      map[string]string
	ForwardRules   []ForwardRuleInfo
	AuthEnabled    bool
	UpstreamSOCKS5 string
}

func NewTracker() *Tracker {
	return &Tracker{
		startedAt: time.Now().UTC(),
		Listeners: make(map[string]string),
	}
}

func (t *Tracker) IncSocks() func() {
	t.socksActive.Add(1)
	t.socksTotal.Add(1)
	return func() { t.socksActive.Add(-1) }
}

func (t *Tracker) IncHTTP() func() {
	t.httpActive.Add(1)
	t.httpTotal.Add(1)
	return func() { t.httpActive.Add(-1) }
}

func (t *Tracker) IncForward() func() {
	t.fwdActive.Add(1)
	t.fwdTotal.Add(1)
	return func() { t.fwdActive.Add(-1) }
}

func (t *Tracker) AddTx(n int64) {
	if n > 0 {
		t.bytesTx.Add(n)
	}
}

func (t *Tracker) AddRx(n int64) {
	if n > 0 {
		t.bytesRx.Add(n)
	}
}

func (t *Tracker) IncDialError() {
	t.dialErrors.Add(1)
}

func (t *Tracker) IncAuthFailure() {
	t.authFailures.Add(1)
}

func (t *Tracker) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		mode := "unknown"
		if t.ModeProvider != nil {
			mode = t.ModeProvider()
		}
		tunUp := false
		if t.TunUpProvider != nil {
			tunUp = t.TunUpProvider()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":        "ok",
			"routing_mode":  mode,
			"tailscale_tun": tunUp,
		})
	})

	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		mode := "unknown"
		if t.ModeProvider != nil {
			mode = t.ModeProvider()
		}
		tunUp := false
		if t.TunUpProvider != nil {
			tunUp = t.TunUpProvider()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":          "ok",
			"version":         t.Version,
			"uptime_seconds":  int64(time.Since(t.startedAt).Seconds()),
			"routing_mode":    mode,
			"tailscale_tun":   tunUp,
			"upstream_socks5": t.UpstreamSOCKS5,
			"auth_enabled":    t.AuthEnabled,
			"listeners":       t.Listeners,
			"port_forwards":   t.ForwardRules,
			"connections": map[string]any{
				"socks5_active":  t.socksActive.Load(),
				"socks5_total":   t.socksTotal.Load(),
				"http_active":    t.httpActive.Load(),
				"http_total":     t.httpTotal.Load(),
				"forward_active": t.fwdActive.Load(),
				"forward_total":  t.fwdTotal.Load(),
			},
			"traffic": map[string]any{
				"bytes_tx":      t.bytesTx.Load(),
				"bytes_rx":      t.bytesRx.Load(),
				"dial_errors":   t.dialErrors.Load(),
				"auth_failures": t.authFailures.Load(),
			},
		})
	})

	return mux
}
