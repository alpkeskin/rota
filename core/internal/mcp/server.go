// Package mcp serves Rota to AI agents over the Model Context Protocol at /mcp.
// Agents sign in as a proxy user (allow_mcp) and their traffic goes through
// Rota's own proxy port, so pools, targeting and limits apply unchanged.
package mcp

import (
	"context"
	"net/http"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alpkeskin/rota/core/internal/version"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// Deps is what the MCP endpoint needs from the rest of core.
type Deps struct {
	Users           Authenticator
	AllowIP         func(ip string) bool // proxy port's per-IP limiter; nil = no limit
	ClientIP        func(*http.Request) string
	ProxyPort       int
	PublicProxyAddr string // ROTA_PUBLIC_PROXY_ADDR
	Logger          *logger.Logger
}

// NewHandler returns the /mcp handler: IP limit (429), Basic auth (401), then
// a stateless Streamable HTTP MCP server.
func NewHandler(d Deps) http.Handler {
	auth := &authCache{users: d.Users, ok: make(map[[32]byte]time.Time)}
	schemas := sdk.NewSchemaCache()
	mcpHandler := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		s := sdk.NewServer(&sdk.Implementation{Name: "rota", Version: version.Version}, &sdk.ServerOptions{SchemaCache: schemas})
		addFetchURL(s, d)
		addGetProxy(s, d, r)
		return s
	}, &sdk.StreamableHTTPOptions{Stateless: true})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.AllowIP != nil && !d.AllowIP(d.ClientIP(r)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || !auth.allowed(r.Context(), user, pass) {
			unauthorized(w)
			return
		}
		ctx := context.WithValue(r.Context(), callerKey{}, Caller{Username: user, Password: pass})
		mcpHandler.ServeHTTP(w, r.WithContext(ctx))
	})
}
