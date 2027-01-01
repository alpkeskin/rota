package services

import (
	"context"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// Turning retention off must remove TimescaleDB's own policy, which deletes
// rows no matter what Rota does. Needs a TimescaleDB ROTA_TEST_DSN.
func TestLogRetentionOffRemovesPolicy(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if !db.HasTimescale() {
		t.Skip("plain PostgreSQL has no policies")
	}
	s := NewLogCleanupService(db, repository.NewSettingsRepository(db), logger.New("error"))
	cfg := models.LogRetentionSettings{Enabled: true, RetentionDays: 30, CompressionAfterDays: 7, CleanupIntervalHours: 24}
	for _, on := range []bool{true, false, true} {
		cfg.Enabled = on
		if err := s.runCleanup(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM timescaledb_information.jobs
			WHERE proc_name = 'policy_retention' AND hypertable_name = 'logs' AND hypertable_schema = current_schema()`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if (n == 1) != on {
			t.Fatalf("enabled=%v: %d retention policies", on, n)
		}
	}
}
