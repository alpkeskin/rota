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

	if db.HasTimescale() {
		var installed bool
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='timescaledb')`).Scan(&installed); err != nil || !installed {
			t.Fatalf("HasTimescale() but extension not installed (err=%v)", err)
		}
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

// TestDetectTimescaleApacheLicense: the Apache-licensed TimescaleDB has no
// compression policies, so Rota must treat it as plain PostgreSQL instead of
// failing to migrate. Runs only against a server with timescaledb.license=apache.
func TestDetectTimescaleApacheLicense(t *testing.T) {
	pool := dbtest.Pool(t)
	var license string
	if err := pool.QueryRow(context.Background(), `SELECT COALESCE(current_setting('timescaledb.license', true), '')`).Scan(&license); err != nil {
		t.Fatal(err)
	}
	if license != "apache" {
		t.Skipf("needs timescaledb.license=apache, server has %q", license)
	}
	db := database.NewFromPool(pool, logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate on apache-licensed TimescaleDB: %v", err)
	}
	if db.HasTimescale() {
		t.Fatal("HasTimescale() = true with the apache license; compression policies would fail")
	}
}
