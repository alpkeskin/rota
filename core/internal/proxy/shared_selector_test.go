package proxy

import (
	"context"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// Users on the same pool share one selector, so the pool is read once per
// refresh instead of once per user. A pool whose rotation settings changed
// gets a new selector for chains built after the change.
func TestUsersOnOnePoolShareOneSelector(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pools := repository.NewPoolRepository(db)
	pool, err := pools.Create(ctx, models.CreatePoolRequest{Name: "shared", RotationMethod: "random", StickCount: 1, Enabled: true, SyncMode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	for _, name := range []string{"alice", "bob", "carol"} {
		if _, err := users.Create(ctx, models.CreateProxyUserRequest{Username: name, Password: "pw-123456", Enabled: true, MaxRetries: 3, MainPoolID: &pool.ID}); err != nil {
			t.Fatal(err)
		}
	}
	m := NewUserAuthMiddleware(users, pools, db, nil, &models.RotationSettings{}, logger.New("error"))
	chain := func(user string) *PoolChain {
		t.Helper()
		r, resp := m.HandleRequest(proxyAuthReq(user, "pw-123456"))
		if resp != nil {
			t.Fatalf("%s: %d", user, resp.StatusCode)
		}
		return r.Context().Value(UserChainContextKey).(*PoolChain)
	}
	a, b := chain("alice"), chain("bob")
	if a.selectors[0] != b.selectors[0] {
		t.Fatal("two users on one pool got separate selectors")
	}
	if n := m.refreshLive(ctx); n != 1 {
		t.Fatalf("refresh read %d selectors, want 1", n)
	}

	if _, err := pools.Update(ctx, pool.ID, models.UpdatePoolRequest{RotationMethod: "roundrobin"}); err != nil {
		t.Fatal(err)
	}
	if c := chain("carol"); c.selectors[0] == a.selectors[0] || c.selectors[0].method != "roundrobin" {
		t.Fatalf("changed pool reused the old selector (method %q)", c.selectors[0].method)
	}
}
