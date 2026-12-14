package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

// TestExportWorkingProxiesOnlyOwnPools: the export returns upstream credentials,
// so a proxy user may only export the pools assigned to them.
func TestExportWorkingProxiesOnlyOwnPools(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pools := repository.NewPoolRepository(db)
	users := repository.NewUserRepository(db)

	newPool := func(name string) int {
		p, err := pools.Create(ctx, models.CreatePoolRequest{Name: name, RotationMethod: "roundrobin", StickCount: 1})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	own, fallback, other := newPool("own"), newPool("fallback"), newPool("other")
	if _, err := users.Create(ctx, models.CreateProxyUserRequest{
		Username: "alice", Password: "secret-1", Enabled: true,
		AllowWorkingProxiesExport: true, MainPoolID: &own, FallbackPoolIDs: []int{fallback}, MaxRetries: 3,
	}); err != nil {
		t.Fatal(err)
	}

	h := NewUserHandler(users, pools, logger.New("error"), nil)
	for _, tc := range []struct {
		pool string
		want int
	}{
		{"", 200},
		{fmt.Sprint(own), 200},
		{fmt.Sprint(fallback), 200},
		{"fallback", 200},
		{fmt.Sprint(other), 403},
		{"other", 403},
	} {
		rec := httptest.NewRecorder()
		url := "/api/v1/proxy-users/export-working-proxies?username=alice&password=secret-1&pool=" + tc.pool
		h.ExportWorkingProxies(rec, httptest.NewRequest("GET", url, nil))
		if rec.Code != tc.want {
			t.Errorf("pool=%q: status %d, want %d (%s)", tc.pool, rec.Code, tc.want, rec.Body.String())
		}
	}
}

// TestUserChangesForgetCachedAuth: the proxy caches credentials, so editing or
// deleting a user must drop that cache or the old login keeps working.
func TestUserChangesForgetCachedAuth(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	u, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "bob", Password: "secret-1", Enabled: true, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}

	var forgotten []string
	h := NewUserHandler(users, repository.NewPoolRepository(db), logger.New("error"), func(name string) {
		forgotten = append(forgotten, name)
	})
	route := func(method, body string, fn http.HandlerFunc) {
		req := httptest.NewRequest(method, "/", strings.NewReader(body))
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", fmt.Sprint(u.ID))
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
		rec := httptest.NewRecorder()
		fn(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d (%s)", method, rec.Code, rec.Body.String())
		}
	}
	route("PUT", `{"password":"secret-2"}`, h.Update)
	route("DELETE", "", h.Delete)
	if !slices.Equal(forgotten, []string{"bob", "bob"}) {
		t.Fatalf("forgotten = %v, want [bob bob]", forgotten)
	}
}

// TestProxyUserNameRejectsTargetSegments: "-country-" and the other target
// keys make a name ambiguous with targeting syntax, so new users can't use
// them. Users created before v3 keep working and stay editable.
func TestProxyUserNameRejectsTargetSegments(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	h := NewUserHandler(users, repository.NewPoolRepository(db), logger.New("error"), nil)

	rec := httptest.NewRecorder()
	body := `{"username":"alice-country-x","password":"secret-1","enabled":true}`
	h.Create(rec, httptest.NewRequest("POST", "/api/v1/proxy-users", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "country") {
		t.Fatalf("create: got %d %s, want 400 naming country", rec.Code, rec.Body)
	}

	old, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "old-city-x", Password: "secret-1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/v1/proxy-users/x", strings.NewReader(`{"max_retries":4}`))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", fmt.Sprint(old.ID))
	h.Update(rec, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update legacy user: got %d %s, want 200", rec.Code, rec.Body)
	}
}
