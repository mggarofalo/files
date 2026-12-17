package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const aud = "test-aud"

type idp struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	issuer string
}

func newIDP(t *testing.T) *idp {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &idp{key: key}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	}))
	t.Cleanup(p.srv.Close)
	p.issuer = p.srv.URL
	return p
}

func (p *idp) token(t *testing.T, key *rsa.PrivateKey, issuer, audience, email string, exp time.Time) string {
	t.Helper()
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1").WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	claims := map[string]any{
		"iss": issuer, "aud": []string{audience}, "email": email,
		"exp": exp.Unix(), "iat": time.Now().Add(-time.Minute).Unix(), "sub": "u1",
	}
	s, err := jwt.Signed(sig).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func handler(t *testing.T, p *idp) http.Handler {
	t.Helper()
	a, err := NewAccess(context.Background(), p.issuer, p.srv.URL+"/cdn-cgi/access/certs", aud, []string{"Owner@Example.com"})
	if err != nil {
		t.Fatal(err)
	}
	g := &Guard{
		Access:     a,
		LocalToken: "local-token-0123456789-0123456789",
		Public:     func(path string) bool { return path == "/healthz" || strings.HasPrefix(path, "/s/") },
		Log:        slog.New(slog.DiscardHandler),
	}
	return g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "who="+Principal(r.Context()))
	}))
}

func TestGuard(t *testing.T) {
	p := newIDP(t)
	h := handler(t, p)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	hour := time.Now().Add(time.Hour)
	good := p.token(t, p.key, p.issuer, aud, "owner@example.com", hour)

	cases := []struct {
		name    string
		path    string
		headers map[string]string
		status  int
		body    string
	}{
		{"public share", "/s/abc", map[string]string{"Cf-Ray": "x"}, 200, "who="},
		{"public health", "/healthz", nil, 200, "who="},
		{"valid owner", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": good}, 200, "who=owner@example.com"},
		{"assertion without cf-ray", "/", map[string]string{"Cf-Access-Jwt-Assertion": good}, 200, "who=owner@example.com"},
		{"other email", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": p.token(t, p.key, p.issuer, aud, "eve@example.com", hour)}, 403, ""},
		{"other audience", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": p.token(t, p.key, p.issuer, "other-app", "owner@example.com", hour)}, 403, ""},
		{"other issuer", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": p.token(t, p.key, "https://evil.example", aud, "owner@example.com", hour)}, 403, ""},
		{"expired", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": p.token(t, p.key, p.issuer, aud, "owner@example.com", time.Now().Add(-time.Hour))}, 403, ""},
		{"wrong signing key", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": p.token(t, other, p.issuer, aud, "owner@example.com", hour)}, 403, ""},
		{"garbage", "/", map[string]string{"Cf-Ray": "x", "Cf-Access-Jwt-Assertion": "not.a.jwt"}, 403, ""},
		{"cloudflare with only bearer", "/", map[string]string{"Cf-Ray": "x", "Authorization": "Bearer local-token-0123456789-0123456789"}, 403, ""},
		{"loopback bearer", "/", map[string]string{"Authorization": "Bearer local-token-0123456789-0123456789"}, 200, "who=local"},
		{"loopback wrong token", "/", map[string]string{"Authorization": "Bearer nope"}, 401, ""},
		{"loopback nothing", "/", nil, 401, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), "GET", c.path, nil)
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, c.status, rec.Body)
			}
			if c.body != "" && rec.Body.String() != c.body {
				t.Errorf("body = %q, want %q", rec.Body, c.body)
			}
		})
	}
}

func TestNoAccessConfigured(t *testing.T) {
	g := &Guard{LocalToken: "t", Log: slog.New(slog.DiscardHandler)}
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	req.Header.Set("Cf-Ray", "x")
	req.Header.Set("Authorization", "Bearer t")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("status = %d", rec.Code)
	}
	if _, err := NewAccess(context.Background(), "", "", "", nil); err == nil {
		t.Error("NewAccess accepted an empty config")
	}
}
