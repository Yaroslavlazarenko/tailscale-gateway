package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCredentialsDisabled(t *testing.T) {
	c := Credentials{}
	if c.Enabled() {
		t.Fatal("expected empty credentials to be disabled")
	}
	if !c.Verify("anyone", "anything") {
		t.Fatal("expected disabled credentials to allow any user/pass")
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
	if !c.VerifyHTTPProxyAuth(req) {
		t.Fatal("expected disabled credentials to allow unauthenticated HTTP request")
	}
}

func TestCredentialsVerifyAndHTTP(t *testing.T) {
	c := Credentials{Username: "alice", Password: "s3cret:password"}
	if !c.Enabled() {
		t.Fatal("expected credentials to be enabled")
	}
	if !c.Verify("alice", "s3cret:password") {
		t.Fatal("expected exact credentials to verify")
	}
	if c.Verify("alice", "wrong") || c.Verify("bob", "s3cret:password") {
		t.Fatal("expected mismatched credentials to fail")
	}

	req := httptest.NewRequest(http.MethodConnect, "example.com:443", nil)
	if c.VerifyHTTPProxyAuth(req) {
		t.Fatal("expected missing Proxy-Authorization header to fail")
	}

	req.Header.Set("Proxy-Authorization", "Bearer token")
	if c.VerifyHTTPProxyAuth(req) {
		t.Fatal("expected non-Basic Proxy-Authorization header to fail")
	}

	token := base64.StdEncoding.EncodeToString([]byte("alice:s3cret:password"))
	req.Header.Set("Proxy-Authorization", "basic "+token)
	if !c.VerifyHTTPProxyAuth(req) {
		t.Fatal("expected valid Basic Proxy-Authorization header to succeed")
	}
}
