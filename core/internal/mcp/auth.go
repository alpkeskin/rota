package mcp

import (
	"context"
	"crypto/sha256"
	"net/http"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
)

// Authenticator checks a proxy user's credentials (UserRepository satisfies it).
type Authenticator interface {
	Authenticate(ctx context.Context, username, password string) (*models.ProxyUser, error)
}

// Caller is the proxy user an MCP request runs as; the password is kept for
// the tools, which reach the proxy port with the same credentials.
type Caller struct{ Username, Password string }

type callerKey struct{}

// CallerFrom returns the authenticated caller of an MCP request.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// authCache remembers accepted credentials for 60 s, so bcrypt runs once per
// minute per user instead of on every MCP message.
type authCache struct {
	users Authenticator
	mu    sync.Mutex
	ok    map[[32]byte]time.Time
}

func (a *authCache) allowed(ctx context.Context, username, password string) bool {
	key := sha256.Sum256([]byte(username + "\x00" + password))
	now := time.Now()
	a.mu.Lock()
	until, hit := a.ok[key]
	a.mu.Unlock()
	if hit && now.Before(until) {
		return true
	}
	u, err := a.users.Authenticate(ctx, username, password)
	if err != nil || u == nil || !u.Enabled || !u.AllowMCP {
		return false
	}
	a.mu.Lock()
	for k, t := range a.ok { // drop expired entries; the map stays as small as active users
		if now.After(t) {
			delete(a.ok, k)
		}
	}
	a.ok[key] = now.Add(time.Minute)
	a.mu.Unlock()
	return true
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="rota-mcp"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}
