package auth

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
)

type Credentials struct {
	Username string
	Password string
}

func (c Credentials) Enabled() bool {
	return c.Username != "" || c.Password != ""
}

func (c Credentials) Verify(user, pass string) bool {
	if !c.Enabled() {
		return true
	}
	userMatch := subtle.ConstantTimeCompare([]byte(user), []byte(c.Username)) == 1
	passMatch := subtle.ConstantTimeCompare([]byte(pass), []byte(c.Password)) == 1
	return userMatch && passMatch
}

func (c Credentials) VerifyHTTPProxyAuth(r *http.Request) bool {
	if !c.Enabled() {
		return true
	}
	header := r.Header.Get("Proxy-Authorization")
	if header == "" {
		return false
	}
	const prefix = "Basic "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(header[len(prefix):]))
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(decoded), ":", 2)
	if len(parts) != 2 {
		return false
	}
	return c.Verify(parts[0], parts[1])
}
