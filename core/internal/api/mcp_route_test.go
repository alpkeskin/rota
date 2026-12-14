package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/config"
	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestAuthRateLimiterNoGlobal(t *testing.T) {
	rl := newAuthRateLimiter(3, 15, 15, 0, 5, false, logger.New("error"))
	h := rl.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	hit := func(ip string) int {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 10; i++ {
		if c := hit("10.0.0." + string(rune('a'+i))); c != http.StatusUnauthorized {
			t.Fatalf("IP %d: %d, globalMax 0 must not lock everyone out", i, c)
		}
	}
	for i := 0; i < 3; i++ {
		hit("10.0.1.1")
	}
	if c := hit("10.0.1.1"); c != http.StatusTooManyRequests {
		t.Errorf("4th failure from one IP: %d, want 429", c)
	}
}

func TestMCPWrongPasswordDoesNotLockLogin(t *testing.T) {
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		AdminUser: "admin", AdminPass: "admin-pass-123", AdminPassGenerated: true,
		AuthIPMaxAttempts: 3, AuthIPWindowMinutes: 15, AuthIPBlockMinutes: 15,
		AuthGlobalMaxPerMinute: 1000, AuthGlobalLockoutMin: 1,
		ProxyPort: 8000, JWTSecret: strings.Repeat("k", 32),
	}
	s := New(cfg, logger.New("error"), db)
	t.Cleanup(s.cancelServices)

	do := func(r *http.Request) int {
		r.RemoteAddr = "198.51.100.7:4000"
		w := httptest.NewRecorder()
		s.router.ServeHTTP(w, r)
		return w.Code
	}
	mcpReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("ghost:wrong")))
		return r
	}
	for i := 0; i < 3; i++ {
		if c := do(mcpReq()); c != http.StatusUnauthorized {
			t.Fatalf("bad /mcp attempt %d: %d, want 401", i+1, c)
		}
	}
	if c := do(mcpReq()); c != http.StatusTooManyRequests {
		t.Fatalf("4th bad /mcp attempt: %d, want 429", c)
	}
	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"nope"}`))
	login.Header.Set("Content-Type", "application/json")
	if c := do(login); c != http.StatusUnauthorized {
		t.Errorf("admin login after /mcp lockout: %d, want 401", c)
	}
}
