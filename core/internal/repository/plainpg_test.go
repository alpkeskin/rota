package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// migratedDB returns a fully migrated DB in its own schema.
func migratedDB(t *testing.T) *database.DB {
	t.Helper()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

func TestDateBinDailyBuckets(t *testing.T) {
	db := migratedDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO proxy_requests (timestamp, proxy_address, method, response_time, success) VALUES
			(LOCALTIMESTAMP::date - INTERVAL '1 minute', 'a:1', 'GET', 100, true),
			(LOCALTIMESTAMP::date + INTERVAL '1 minute', 'a:1', 'GET', 300, true)`); err != nil {
		t.Fatal(err)
	}
	var today time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT LOCALTIMESTAMP::date::timestamp`).Scan(&today); err != nil {
		t.Fatal(err)
	}

	points, err := NewDashboardRepository(db).GetResponseTimeChart(ctx, "1d")
	if err != nil {
		t.Fatalf("GetResponseTimeChart: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("want 2 daily buckets, got %d: %+v", len(points), points)
	}
	wantY, wantT := today.AddDate(0, 0, -1).Format("02 Jan"), today.Format("02 Jan")
	if points[0].Time != wantY || points[0].Value != 100 || points[1].Time != wantT || points[1].Value != 300 {
		t.Fatalf("got %+v, want [%s 100] [%s 300]", points, wantY, wantT)
	}
}

func TestPurgeOlderThan(t *testing.T) {
	db := migratedDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO logs (timestamp, level, message)
		SELECT LOCALTIMESTAMP - INTERVAL '40 days', 'info', 'old' FROM generate_series(1,5);
		INSERT INTO logs (timestamp, level, message)
		SELECT LOCALTIMESTAMP - INTERVAL '1 day', 'info', 'new' FROM generate_series(1,3);`); err != nil {
		t.Fatal(err)
	}
	repo := NewLogRepository(db)

	n, err := repo.PurgeOlderThan(ctx, "logs", 30, 2)
	if err != nil || n != 5 {
		t.Fatalf("PurgeOlderThan = %d, %v; want 5, nil", n, err)
	}
	var left int
	if err := db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM logs`).Scan(&left); err != nil || left != 3 {
		t.Fatalf("rows left = %d (%v), want 3", left, err)
	}
	if _, err := repo.PurgeOlderThan(ctx, "users", 30, 2); err == nil {
		t.Fatal("PurgeOlderThan(users) succeeded; want error for a non-allowlisted table")
	}
}
