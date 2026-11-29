package proxy

import (
	"context"
	"fmt"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ensurePoolTables creates the minimal pool tables the selector tests need;
// openTestDB only creates proxies. Non-destructive (CREATE IF NOT EXISTS)
// because test packages share the same ROTA_TEST_DSN.
func ensurePoolTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	statements := []string{
		`CREATE TABLE IF NOT EXISTS proxy_pools (
			id              SERIAL PRIMARY KEY,
			name            VARCHAR(255) NOT NULL,
			rotation_method VARCHAR(30) NOT NULL DEFAULT 'roundrobin',
			stick_count     INTEGER NOT NULL DEFAULT 10,
			enabled         BOOLEAN NOT NULL DEFAULT true,
			created_at      TIMESTAMP NOT NULL DEFAULT NOW(),
			updated_at      TIMESTAMP NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS pool_proxies (
			pool_id  INTEGER NOT NULL,
			proxy_id INTEGER NOT NULL,
			added_at TIMESTAMP NOT NULL DEFAULT NOW(),
			PRIMARY KEY (pool_id, proxy_id)
		)`,
	}
	for _, stmt := range statements {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			t.Fatalf("create pool tables: %v", err)
		}
	}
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
	tdb := openTestDB(t)
	ensurePoolTables(t, tdb.Pool)
	ctx := context.Background()

	const prefix = "selector-proto-"

	// Clean up leftovers from an earlier interrupted run (shared test DB).
	allIDs := []int{}
	rows, err := tdb.Pool.Query(ctx, `SELECT id FROM proxies WHERE address LIKE $1`, prefix+"%")
	if err != nil {
		t.Fatalf("find leftover proxies: %v", err)
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan leftover proxy: %v", err)
		}
		allIDs = append(allIDs, id)
	}
	rows.Close()
	if len(allIDs) > 0 {
		tdb.Pool.Exec(ctx, `DELETE FROM pool_proxies WHERE proxy_id = ANY($1::int[])`, allIDs)
		tdb.Pool.Exec(ctx, `DELETE FROM proxies WHERE id = ANY($1::int[])`, allIDs)
		allIDs = nil
	}

	protocols := []string{"http", "socks5", "https"}
	ids := make(map[string]int, len(protocols))
	for i, proto := range protocols {
		id := insertTestProxyWithProtocol(t, tdb.Pool, fmt.Sprintf("%s%d.invalid:8080", prefix, i), proto, "active")
		ids[proto] = id
		allIDs = append(allIDs, id)
	}

	var poolID int
	err = tdb.Pool.QueryRow(ctx,
		`INSERT INTO proxy_pools (name, rotation_method) VALUES ($1, 'roundrobin') RETURNING id`,
		prefix+"pool").Scan(&poolID)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	for _, id := range allIDs {
		if _, err := tdb.Pool.Exec(ctx,
			`INSERT INTO pool_proxies (pool_id, proxy_id) VALUES ($1, $2)`, poolID, id); err != nil {
			t.Fatalf("add pool member: %v", err)
		}
	}
	t.Cleanup(func() {
		cctx := context.Background()
		tdb.Pool.Exec(cctx, `DELETE FROM pool_proxies WHERE pool_id=$1`, poolID)
		tdb.Pool.Exec(cctx, `DELETE FROM proxy_pools WHERE id=$1`, poolID)
		tdb.Pool.Exec(cctx, `DELETE FROM pool_proxies WHERE proxy_id = ANY($1::int[])`, allIDs)
		tdb.Pool.Exec(cctx, `DELETE FROM proxies WHERE id = ANY($1::int[])`, allIDs)
	})

	db := &database.DB{Pool: tdb.Pool}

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
		p, err := ps.Select(ctx)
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
		p, err := psAll.Select(ctx)
		if err != nil {
			t.Fatalf("select %d: %v", i, err)
		}
		seen[p.Protocol] = true
	}
	if len(seen) != 3 {
		t.Fatalf("expected all 3 protocols among candidates, saw %v", seen)
	}
}
