package repository

import (
	"context"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
)

// TestUpsertManyCountsCreatedAndUpdates: a source refetch must report only
// new rows as created, refresh auth on existing ones, and keep saving the
// good rows of a batch when one row is rejected.
func TestUpsertManyCountsCreatedAndUpdates(t *testing.T) {
	ctx := context.Background()
	r := NewProxyRepository(migratedDB(t))
	pw := func(s string) *string { return &s }

	created, failed, err := r.UpsertMany(ctx, []models.CreateProxyRequest{
		{Address: "203.0.113.1:8080", Protocol: "http"},
		{Address: "203.0.113.2:8080", Protocol: "http", Password: pw("old")},
	})
	if err != nil || created != 2 || failed != 0 {
		t.Fatalf("first upsert: created=%d failed=%d err=%v", created, failed, err)
	}

	tooLong := strings.Repeat("a", 300) + ":8080" // address is VARCHAR(255)
	created, failed, err = r.UpsertMany(ctx, []models.CreateProxyRequest{
		{Address: "203.0.113.2:8080", Protocol: "http", Password: pw("new")},
		{Address: "203.0.113.3:8080", Protocol: "socks5"},
		{Address: tooLong, Protocol: "http"},
	})
	if err == nil || created != 1 || failed != 1 {
		t.Fatalf("second upsert: created=%d failed=%d err=%v", created, failed, err)
	}

	var got string
	if err := r.db.Pool.QueryRow(ctx,
		`SELECT password FROM proxies WHERE address = '203.0.113.2:8080'`).Scan(&got); err != nil || got != "new" {
		t.Fatalf("password = %q, err = %v; want refreshed to new", got, err)
	}
	var n int
	if err := r.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM proxies`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("rows = %d, err = %v; want 3", n, err)
	}
}
