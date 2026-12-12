package database_test

import (
	"context"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func migrated(t *testing.T) *database.DB {
	t.Helper()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

func TestMigratePlainPostgres(t *testing.T) {
	db := migrated(t)
	ctx := context.Background()

	var available bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_available_extensions WHERE name='timescaledb')`).Scan(&available); err != nil {
		t.Fatal(err)
	}
	if db.HasTimescale() != available {
		t.Fatalf("HasTimescale()=%v, extension available=%v", db.HasTimescale(), available)
	}
	for _, table := range []string{"logs", "proxy_requests", "proxies", "proxy_sources"} {
		var ok bool
		if err := db.Pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Errorf("table %s missing (err=%v)", table, err)
		}
	}
}

func TestMigrateIdempotent(t *testing.T) {
	db := migrated(t)
	ctx := context.Background()
	count := func() (n int) {
		if err := db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if after := count(); after != before {
		t.Fatalf("schema_migrations rows %d → %d", before, after)
	}
}
