// Package auth decides who may reach the app. Two ways in, and nothing else:
//
//   - Through Cloudflare (the request carries Cf-Ray or an Access assertion): a
//     Cloudflare Access JWT in Cf-Access-Jwt-Assertion, checked for signature,
//     issuer, audience, expiry and an allowed email. The local token is never
//     accepted on this path, so a leaked local token is useless from outside.
//   - Directly (the loopback port on the host): Authorization: Bearer <token>.
//
// Public paths (share links, health) skip both; their handlers do their own checks.
package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Access verifies Cloudflare Access JWTs for one application.
type Access struct {
	verifier *oidc.IDTokenVerifier
	allowed  map[string]bool
}

// NewAccess builds a verifier. issuer is https://<team>.cloudflareaccess.com;
// certsURL is normally issuer + "/cdn-cgi/access/certs".
func NewAccess(ctx context.Context, issuer, certsURL, audience string, emails []string) (*Access, error) {
	if issuer == "" || audience == "" || len(emails) == 0 {
		return nil, errors.New("cloudflare access needs a team domain, an AUD tag and an allowed email")
	}
	keys := oidc.NewRemoteKeySet(ctx, certsURL)
	a := &Access{
		verifier: oidc.NewVerifier(issuer, keys, &oidc.Config{ClientID: audience}),
		allowed:  map[string]bool{},
	}
	for _, e := range emails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			a.allowed[e] = true
		}
	}
	return a, nil
}

// Verify returns the token's email if it is valid and allowed.
func (a *Access) Verify(ctx context.Context, token string) (string, error) {
	t, err := a.verifier.Verify(ctx, token)
	if err != nil {
		return "", err
	}
	var c struct {
		Email string `json:"email"`
	}
	if err := t.Claims(&c); err != nil {
		return "", err
	}
	email := strings.ToLower(c.Email)
	if !a.allowed[email] {
		return "", errors.New("email not allowed")
	}
	return email, nil
}

// Guard is the middleware.
type Guard struct {
	Access     *Access // nil: every request through Cloudflare is refused
	LocalToken string  // "": every direct request is refused
	Public     func(path string) bool
	Log        *slog.Logger
}

type principalKey struct{}

// Principal returns who the request was authenticated as ("" on public paths).
func Principal(ctx context.Context) string {
	p, _ := ctx.Value(principalKey{}).(string)
	return p
}

// Wrap guards next.
func (g *Guard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.Public != nil && g.Public(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		who, status, reason := g.authenticate(r)
		if status != 0 {
			g.Log.Warn("refused", "method", r.Method, "path", r.URL.Path, "status", status, "reason", reason)
			http.Error(w, http.StatusText(status), status)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, who)))
	})
}

func (g *Guard) authenticate(r *http.Request) (who string, status int, reason string) {
	assertion := r.Header.Get("Cf-Access-Jwt-Assertion")
	if r.Header.Get("Cf-Ray") != "" || assertion != "" {
		switch {
		case g.Access == nil:
			return "", http.StatusForbidden, "cloudflare access not configured"
		case assertion == "":
			return "", http.StatusForbidden, "missing access token"
		}
		email, err := g.Access.Verify(r.Context(), assertion)
		if err != nil {
			return "", http.StatusForbidden, "access token refused: " + err.Error()
		}
		return email, 0, ""
	}
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if g.LocalToken == "" || !strings.EqualFold(scheme, "bearer") || token == "" {
		return "", http.StatusUnauthorized, "missing credentials"
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(g.LocalToken)) != 1 {
		return "", http.StatusUnauthorized, "wrong local token"
	}
	return "local", 0, ""
}
