package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
)

// Auto-sync runs every minute: members that stay must not be rewritten, and
// only the proxies that stopped matching leave.
func TestSyncPoolByFiltersOnlyWritesChanges(t *testing.T) {
	db := migratedDB(t)
	ctx := context.Background()
	repo := NewPoolRepository(db)
	pool, err := repo.Create(ctx, models.CreatePoolRequest{Name: "tagged", RotationMethod: "random", StickCount: 1, Enabled: true, SyncMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetTagFilters(ctx, pool.ID, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	ids := make([]int, 3)
	for i, addr := range []string{"10.9.0.1:80", "10.9.0.2:80", "10.9.0.3:80"} {
		if err := db.Pool.QueryRow(ctx, `INSERT INTO proxies (address, protocol, status, tags) VALUES ($1, 'http', 'active', ARRAY['keep']) RETURNING id`, addr).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	if n, _, err := repo.SyncPoolByFilters(ctx, *pool); err != nil || n != 3 {
		t.Fatalf("first sync = %d, %v", n, err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE pool_proxies SET added_at = $1 WHERE pool_id = $2`, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), pool.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE proxies SET tags = '{}' WHERE id = $1`, ids[2]); err != nil {
		t.Fatal(err)
	}

	n, added, err := repo.SyncPoolByFilters(ctx, *pool)
	if err != nil || n != 2 || len(added) != 0 {
		t.Fatalf("second sync = %d, added %v, %v", n, added, err)
	}
	var kept, rewritten, gone int
	if err := db.Pool.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE added_at = '2020-01-01'),
		COUNT(*) FILTER (WHERE added_at <> '2020-01-01'),
		COUNT(*) FILTER (WHERE proxy_id = $2)
		FROM pool_proxies WHERE pool_id = $1`, pool.ID, ids[2]).Scan(&kept, &rewritten, &gone); err != nil {
		t.Fatal(err)
	}
	if kept != 2 || rewritten != 0 || gone != 0 {
		t.Fatalf("members kept %d, rewritten %d, removed one still there %d; want 2, 0, 0", kept, rewritten, gone)
	}
}
