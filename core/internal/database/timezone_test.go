package database_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/config"
	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/jackc/pgx/v5"
)

// Timestamps are stored without a zone and read back as UTC, so NOW() must be
// UTC too. A server whose TimeZone is e.g. Europe/Istanbul otherwise writes
// local wall time and the dashboard shows "last check: 3h from now".
func TestNewPinsSessionToUTC(t *testing.T) {
	dsn := os.Getenv("ROTA_TEST_DSN")
	if dsn == "" {
		t.Skip("ROTA_TEST_DSN not set")
	}
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if pc.Password == "" {
		pc.Password = "unused" // DSN() cannot express an empty password; trust auth ignores it
	}
	ctx := context.Background()
	db, err := database.New(ctx, &config.DatabaseConfig{
		Host: pc.Host, Port: int(pc.Port), User: pc.User, Password: pc.Password, Name: pc.Database, SSLMode: "disable",
	}, nil, logger.New("error"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var local time.Time
	if err := db.Pool.QueryRow(ctx, "SELECT LOCALTIMESTAMP").Scan(&local); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(local); d > time.Minute || d < -time.Minute {
		t.Fatalf("LOCALTIMESTAMP is %v away from now; session is not UTC", d)
	}
}
