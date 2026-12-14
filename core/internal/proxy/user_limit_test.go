package proxy

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestUserLimiterWindow(t *testing.T) {
	l := newUserLimiter()
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for i, at := range []time.Duration{0, time.Second} {
		if ok, _ := l.allow("alice", 2, t0.Add(at)); !ok {
			t.Fatalf("request %d denied", i)
		}
	}
	ok, retry := l.allow("alice", 2, t0.Add(2*time.Second))
	if ok || retry < 57*time.Second || retry > 59*time.Second {
		t.Errorf("third request: ok=%v retry=%v, want denied with ~58s", ok, retry)
	}
	if ok, _ := l.allow("bob", 2, t0.Add(2*time.Second)); !ok {
		t.Error("users must have separate budgets")
	}
	if ok, _ := l.allow("alice", 2, t0.Add(61*time.Second)); !ok {
		t.Error("budget must free up after 60s")
	}
	for i := 0; i < 100; i++ {
		if ok, _ := l.allow("carol", 0, t0); !ok {
			t.Fatal("0 means no limit")
		}
	}
}

func TestRequestsPerMinuteEnforced(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	for name, rpm := range map[string]int{"alice": 2, "free": 0} {
		if _, err := users.Create(ctx, models.CreateProxyUserRequest{Username: name, Password: "pw-123456", Enabled: true, MaxRetries: 3, RequestsPerMinute: rpm}); err != nil {
			t.Fatal(err)
		}
	}
	m := NewUserAuthMiddleware(users, repository.NewPoolRepository(db), db, nil, &models.RotationSettings{}, logger.New("error"))

	// Targets share the base user's budget; CONNECT counts like HTTP.
	for _, u := range []string{"alice-country-us", "alice-country-de"} {
		if _, resp := m.HandleRequest(proxyAuthReq(u, "pw-123456")); resp != nil {
			t.Fatalf("%s: %d", u, resp.StatusCode)
		}
	}
	connect := proxyAuthReq("alice", "pw-123456")
	connect.Method = http.MethodConnect
	_, resp := m.HandleRequest(connect)
	if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third request: %v, want 429", resp)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Error("429 needs Retry-After")
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "requests_per_minute") {
		t.Errorf("body %q must name requests_per_minute", body)
	}
	for i := 0; i < 5; i++ {
		if _, resp := m.HandleRequest(proxyAuthReq("free", "pw-123456")); resp != nil {
			t.Fatalf("rpm 0 request %d: %d", i, resp.StatusCode)
		}
	}
}

func TestRateLimitSkipsLoopback(t *testing.T) {
	m := NewRateLimitMiddleware(models.RateLimitSettings{Enabled: true, Interval: 60, MaxRequests: 1})
	req := func(addr string) *http.Response {
		r := proxyAuthReq("x", "y")
		r.RemoteAddr = addr
		_, resp := m.HandleRequest(r)
		return resp
	}
	for _, addr := range []string{"127.0.0.1:5000", "127.0.0.1:5001", "[::1]:5000", "[::1]:5001"} {
		if resp := req(addr); resp != nil {
			t.Errorf("%s limited: %d", addr, resp.StatusCode)
		}
	}
	if resp := req("10.0.0.1:5000"); resp != nil {
		t.Fatalf("first remote request limited")
	}
	if resp := req("10.0.0.1:5001"); resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("second remote request: %v, want 429", resp)
	}
	if !m.Allow("10.0.0.2") || m.Allow("10.0.0.2") {
		t.Error("Allow must spend the same per-IP budget")
	}
}
