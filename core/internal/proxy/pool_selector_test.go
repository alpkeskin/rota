package proxy

import (
	"context"
	"fmt"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/jackc/pgx/v5/pgxpool"
)

// openMigratedTestDB returns a fully migrated DB in its own schema, so the
// selector tests see the real proxies/proxy_pools/proxy_sources tables.
func openMigratedTestDB(t *testing.T) *database.DB {
	t.Helper()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

func insertTestProxyWithProtocol(t *testing.T, pool *pgxpool.Pool, address, protocol, status string) int {
	t.Helper()
	var id int
	err := pool.QueryRow(context.Background(),
		`INSERT INTO proxies (address, protocol, status) VALUES ($1, $2, $3) RETURNING id`,
		address, protocol, status,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert test proxy: %v", err)
	}
	return id
}

// TestPoolSelector_RefreshWithProtocolFilter is a regression test for a bug
// where the protocol filter clause was appended as a raw Go string, so a
// literal "\n" reached Postgres and Refresh failed whenever a protocol
// filter was set on the pool.
func TestPoolSelector_RefreshWithProtocolFilter(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()

	const prefix = "selector-proto-"

	protocols := []string{"http", "socks5", "https"}
	ids := make(map[string]int, len(protocols))
	for i, proto := range protocols {
		id := insertTestProxyWithProtocol(t, db.Pool, fmt.Sprintf("%s%d.invalid:8080", prefix, i), proto, "active")
		ids[proto] = id
	}

	var poolID int
	err := db.Pool.QueryRow(ctx,
		`INSERT INTO proxy_pools (name, rotation_method) VALUES ($1, 'roundrobin') RETURNING id`,
		prefix+"pool").Scan(&poolID)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	for _, id := range ids {
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO pool_proxies (pool_id, proxy_id) VALUES ($1, $2)`, poolID, id); err != nil {
			t.Fatalf("add pool member: %v", err)
		}
	}

	// With a socks5-only filter, every selection must be the socks5 proxy.
	// Before the fix this Refresh returned a SQL syntax error.
	ps := NewPoolSelector(db, models.ProxyPool{ID: poolID, RotationMethod: "roundrobin", ProtocolFilters: []string{"socks5"}})
	if err := ps.Refresh(ctx); err != nil {
		t.Fatalf("refresh with protocol filter: %v", err)
	}
	if !ps.HasActive() {
		t.Fatal("expected active candidates after refresh with protocol filter")
	}
	for i := 0; i < 3; i++ {
		p, err := ps.Select(ctx, nil)
		if err != nil {
			t.Fatalf("select %d: %v", i, err)
		}
		if p.ID != ids["socks5"] || p.Protocol != "socks5" {
			t.Fatalf("select %d = %s (id %d), want socks5 (id %d)", i, p.Protocol, p.ID, ids["socks5"])
		}
	}

	// No protocol filter: all three members are candidates. stick_count=1
	// cycles through them deterministically, so three selections must cover
	// all three protocols exactly once.
	psAll := NewPoolSelector(db, models.ProxyPool{ID: poolID, RotationMethod: "stick", StickCount: 1})
	if err := psAll.Refresh(ctx); err != nil {
		t.Fatalf("refresh without protocol filter: %v", err)
	}
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		p, err := psAll.Select(ctx, nil)
		if err != nil {
			t.Fatalf("select %d: %v", i, err)
		}
		seen[p.Protocol] = true
	}
	if len(seen) != 3 {
		t.Fatalf("expected all 3 protocols among candidates, saw %v", seen)
	}
}
