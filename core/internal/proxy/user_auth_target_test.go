package proxy

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func proxyAuthReq(user, pass string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	r.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass)))
	return r
}

func TestUserAuthReadsTarget(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	for _, name := range []string{"alice", "old-city-x"} {
		if _, err := users.Create(ctx, models.CreateProxyUserRequest{Username: name, Password: "pw-123456", Enabled: true, MaxRetries: 3}); err != nil {
			t.Fatal(err)
		}
	}
	pools := repository.NewPoolRepository(db)
	m := NewUserAuthMiddleware(users, pools, db, nil, &models.RotationSettings{}, logger.New("error"))

	ok := func(user string) (*PoolChain, providers.Target) {
		t.Helper()
		r, resp := m.HandleRequest(proxyAuthReq(user, "pw-123456"))
		if resp != nil {
			t.Fatalf("%s: rejected with %d", user, resp.StatusCode)
		}
		chain, _ := r.Context().Value(UserChainContextKey).(*PoolChain)
		return chain, TargetFrom(r.Context())
	}
	plain, tgt := ok("alice")
	if !tgt.IsZero() {
		t.Errorf("plain login carries target %+v", tgt)
	}
	targeted, tgt := ok("alice-country-us-session-a1")
	if tgt != (providers.Target{Country: "us", Session: "a1"}) {
		t.Errorf("target %+v", tgt)
	}
	if targeted != plain {
		t.Error("targeted login must reuse the base user's cached chain")
	}
	if _, tgt := ok("old-city-x"); !tgt.IsZero() {
		t.Errorf("legacy name must match exactly, got target %+v", tgt)
	}

	_, resp := m.HandleRequest(proxyAuthReq("alice-country-usa", "pw-123456"))
	if resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad target: %v", resp)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "country") {
		t.Errorf("400 body %q must name country", body)
	}
	if _, resp := m.HandleRequest(proxyAuthReq("ghost-country-us", "pw-123456")); resp == nil || resp.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("unknown base user: %v, want 407", resp)
	}

	legacy := NewUserAuthMiddleware(users, pools, db, NewAuthMiddleware(models.AuthenticationSettings{Enabled: true, Username: "root", Password: "rootpw"}), &models.RotationSettings{}, logger.New("error"))
	if _, resp := legacy.HandleRequest(proxyAuthReq("alice-country-us", "wrong")); resp == nil || resp.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("legacy + wrong password: %v, want 407", resp)
	}
}
