package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// Auto-removal counts from when the proxy failed: checks that keep failing
// must not restart the clock, and a recovery must.
func TestDeleteDeadProxies(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r := NewProxyRepository(db)
	exec := func(q string) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []string{"old:1", "recovered:1", "new:1", "live:1"} {
		if _, err := r.Create(ctx, models.CreateProxyRequest{Address: a, Protocol: "http"}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE proxies SET status = 'failed' WHERE address <> 'live:1'`)
	exec(`UPDATE proxies SET failed_since = NOW() - INTERVAL '8 days' WHERE address IN ('old:1', 'recovered:1')`)
	exec(`UPDATE proxies SET status = 'active' WHERE address = 'recovered:1'`)
	exec(`UPDATE proxies SET status = 'failed', last_check = NOW() WHERE address <> 'live:1'`)

	if n, err := r.DeleteDeadProxies(ctx, 7, 0); err != nil || n != 1 {
		t.Fatalf("deleted %d, %v; want only old:1", n, err)
	}
	var left bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxies WHERE address = 'old:1')`).Scan(&left); err != nil || left {
		t.Fatalf("old:1 still stored (%v)", err)
	}
	// The dashboard's import skips duplicates by this error.
	if _, err := r.Create(ctx, models.CreateProxyRequest{Address: "new:1", Protocol: "http"}); !errors.Is(err, ErrProxyExists) {
		t.Fatalf("duplicate: %v", err)
	}
}
