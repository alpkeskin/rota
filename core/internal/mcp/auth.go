package mcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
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
// minute per user instead of on every MCP message. Keyed by username so an
// edit to the user can drop it at once (forget).
type authCache struct {
	users Authenticator
	mu    sync.Mutex
	ok    map[string]signIn
}

type signIn struct {
	digest [32]byte // sha256 of the accepted password
	until  time.Time
}

func (a *authCache) allowed(ctx context.Context, username, password string) (bool, error) {
	digest := sha256.Sum256([]byte(password))
	now := time.Now()
	a.mu.Lock()
	e, hit := a.ok[username]
	a.mu.Unlock()
	if hit && now.Before(e.until) && subtle.ConstantTimeCompare(digest[:], e.digest[:]) == 1 {
		return true, nil
	}
	u, err := a.users.Authenticate(ctx, username, password)
	if err != nil && !errors.Is(err, repository.ErrBadCredentials) {
		return false, err
	}
	if err != nil || u == nil || !u.Enabled || !u.AllowMCP {
		return false, nil
	}
	a.mu.Lock()
	for k, v := range a.ok { // drop expired entries; the map stays as small as active users
		if now.After(v.until) {
			delete(a.ok, k)
		}
	}
	a.ok[username] = signIn{digest: digest, until: now.Add(time.Minute)}
	a.mu.Unlock()
	return true, nil
}

func (a *authCache) forget(username string) {
	a.mu.Lock()
	delete(a.ok, username)
	a.mu.Unlock()
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="rota-mcp"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}
