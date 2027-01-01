package proxy

import (
	"context"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// TestUserAuthCacheHitIsCheap: after the first login, requests must not pay a
// bcrypt comparison each (~50ms of CPU), yet a wrong password is still refused
// and an invalidated user is checked against the database again.
func TestUserAuthCacheHitIsCheap(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	u, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "carol", Password: "secret-1", Enabled: true, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	m := NewUserAuthMiddleware(users, repository.NewPoolRepository(db), db, nil, &models.RotationSettings{}, logger.New("error"))

	if _, err := m.resolve(ctx, "carol", "secret-1"); err != nil {
		t.Fatalf("first login: %v", err)
	}
	start := time.Now()
	for range 30 {
		if _, err := m.resolve(ctx, "carol", "secret-1"); err != nil {
			t.Fatalf("cached login: %v", err)
		}
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("30 cached logins took %v; bcrypt is still on the hot path", d)
	}
	if _, err := m.resolve(ctx, "carol", "wrong"); err == nil {
		t.Fatal("wrong password accepted from cache")
	}

	disabled := false
	if _, err := users.Update(ctx, u.ID, models.UpdateProxyUserRequest{Enabled: &disabled, MaxRetries: 3}); err != nil {
		t.Fatal(err)
	}
	m.InvalidateUser("carol")
	if _, err := m.resolve(ctx, "carol", "secret-1"); err == nil {
		t.Fatal("disabled user accepted after invalidation")
	}
}

// TestBuildChainAppliesProtocolFilterToManualPool is a regression test for a
// bug where buildChain loaded pools with GetByID, which does not load
// filters, so pool.ProtocolFilters was always empty at request time. Auto
// pools were masked by sync (which applies the filter), but manual pools are
// never synced, so a manual pool filtered to socks5 could still hand out
// http proxies.
func TestBuildChainAppliesProtocolFilterToManualPool(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pools := repository.NewPoolRepository(db)
	pool, err := pools.Create(ctx, models.CreatePoolRequest{Name: "manual-proto", RotationMethod: "roundrobin", StickCount: 1, Enabled: true, SyncMode: "manual"})
	if err != nil {
		t.Fatal(err)
	}

	// Hand-picked membership with two protocols, like the dashboard allows.
	var httpID, socks5ID int
	if err := db.Pool.QueryRow(ctx,
		`INSERT INTO proxies (address, protocol, status) VALUES ($1, 'http', 'active') RETURNING id`,
		"manual-proto-http.invalid:8080").Scan(&httpID); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx,
		`INSERT INTO proxies (address, protocol, status) VALUES ($1, 'socks5', 'active') RETURNING id`,
		"manual-proto-socks5.invalid:8080").Scan(&socks5ID); err != nil {
		t.Fatal(err)
	}
	if err := pools.AddProxies(ctx, pool.ID, []int{httpID, socks5ID}); err != nil {
		t.Fatal(err)
	}
	// The protocol filter is set after membership, as a dashboard edit would.
	if err := pools.SetProtocolFilters(ctx, pool.ID, []string{"socks5"}); err != nil {
		t.Fatal(err)
	}

	users := repository.NewUserRepository(db)
	if _, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "dave", Password: "pw-123456", Enabled: true, MaxRetries: 3, MainPoolID: &pool.ID}); err != nil {
		t.Fatal(err)
	}
	m := NewUserAuthMiddleware(users, pools, db, nil, &models.RotationSettings{}, logger.New("error"))

	r, resp := m.HandleRequest(proxyAuthReq("dave", "pw-123456"))
	if resp != nil {
		t.Fatalf("auth: %d", resp.StatusCode)
	}
	chain := r.Context().Value(UserChainContextKey).(*PoolChain)
	sel := chain.selectors[0]

	// Every selection must be the socks5 member; before the fix the selector
	// saw no filter and round-robin served the http proxy too.
	for i := 0; i < 3; i++ {
		p, err := sel.Select(ctx, nil)
		if err != nil {
			t.Fatalf("select %d: %v", i, err)
		}
		if p.ID != socks5ID || p.Protocol != "socks5" {
			t.Fatalf("select %d = %s (id %d), want socks5 (id %d)", i, p.Protocol, p.ID, socks5ID)
		}
	}
}
