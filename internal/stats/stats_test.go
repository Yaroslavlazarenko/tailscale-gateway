package stats

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrackerEndpoints(t *testing.T) {
	tr := NewTracker()
	tr.Version = "1.0.0"
	tr.ModeProvider = func() string { return "direct-tun" }
	tr.TunUpProvider = func() bool { return true }
	tr.AuthEnabled = true
	tr.UpstreamSOCKS5 = "127.0.0.1:1055"
	tr.Listeners["socks5"] = "0.0.0.0:1080"
	tr.ForwardRules = []ForwardRuleInfo{{Listen: "0.0.0.0:15432", Target: "100.64.0.10:5432"}}

	doneSocks := tr.IncSocks()
	doneHTTP := tr.IncHTTP()
	doneFwd := tr.IncForward()
	tr.AddTx(120)
	tr.AddRx(340)
	tr.AddTx(-5)
	tr.IncDialError()
	tr.IncAuthFailure()
	doneHTTP()

	h := tr.Handler()

	// Check /health
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health, got %d", recHealth.Code)
	}
	var healthBody map[string]any
	if err := json.Unmarshal(recHealth.Body.Bytes(), &healthBody); err != nil {
		t.Fatalf("unmarshal /health: %v", err)
	}
	if healthBody["status"] != "ok" || healthBody["routing_mode"] != "direct-tun" || healthBody["tailscale_tun"] != true {
		t.Fatalf("unexpected /health payload: %v", healthBody)
	}

	// Check /status
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, httptest.NewRequest(http.MethodGet, "/status", nil))
	if recStatus.Code != http.StatusOK {
		t.Fatalf("expected 200 on /status, got %d", recStatus.Code)
	}
	var statusBody struct {
		Status      string `json:"status"`
		Version     string `json:"version"`
		AuthEnabled bool   `json:"auth_enabled"`
		Connections struct {
			Socks5Active  int64 `json:"socks5_active"`
			Socks5Total   int64 `json:"socks5_total"`
			HTTPActive    int64 `json:"http_active"`
			HTTPTotal     int64 `json:"http_total"`
			ForwardActive int64 `json:"forward_active"`
			ForwardTotal  int64 `json:"forward_total"`
		} `json:"connections"`
		Traffic struct {
			BytesTx      int64 `json:"bytes_tx"`
			BytesRx      int64 `json:"bytes_rx"`
			DialErrors   int64 `json:"dial_errors"`
			AuthFailures int64 `json:"auth_failures"`
		} `json:"traffic"`
	}
	if err := json.Unmarshal(recStatus.Body.Bytes(), &statusBody); err != nil {
		t.Fatalf("unmarshal /status: %v", err)
	}
	if statusBody.Version != "1.0.0" {
		t.Fatalf("expected version 1.0.0, got %q", statusBody.Version)
	}
	if statusBody.Connections.Socks5Active != 1 || statusBody.Connections.HTTPActive != 0 || statusBody.Connections.HTTPTotal != 1 || statusBody.Connections.ForwardActive != 1 {
		t.Fatalf("unexpected connection counters: %+v", statusBody.Connections)
	}
	if statusBody.Traffic.BytesTx != 120 || statusBody.Traffic.BytesRx != 340 || statusBody.Traffic.DialErrors != 1 || statusBody.Traffic.AuthFailures != 1 {
		t.Fatalf("unexpected traffic counters: %+v", statusBody.Traffic)
	}

	doneSocks()
	doneFwd()
}
