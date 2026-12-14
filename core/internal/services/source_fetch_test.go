package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func newFetchTestService(t *testing.T) (*SourceService, *repository.SourceRepository) {
	t.Helper()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	sourceRepo := repository.NewSourceRepository(db)
	svc := NewSourceService(sourceRepo, repository.NewProxyRepository(db),
		repository.NewPoolRepository(db), nil, logger.New("error"))
	return svc, sourceRepo
}

func serveList(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestFetchDueSourcesSyncsPoolsOnlyAfterAFetch: the minute tick must not
// rebuild every auto pool when no source was due.
func TestFetchDueSourcesSyncsPoolsOnlyAfterAFetch(t *testing.T) {
	ctx := context.Background()
	svc, sourceRepo := newFetchTestService(t)
	var syncs atomic.Int32
	done := make(chan struct{}, 4)
	svc.syncPoolsFunc = func(context.Context) { syncs.Add(1); done <- struct{}{} }

	svc.fetchDueSources(ctx)
	select { // the sync runs in a goroutine: give it time to show up
	case <-done:
		t.Fatal("idle tick synced pools, want no sync")
	case <-time.After(300 * time.Millisecond):
	}

	if _, err := sourceRepo.Create(ctx, models.CreateProxySourceRequest{
		Name: "list", URL: serveList(t, "203.0.113.20:8080\n"), Protocol: "http",
		Enabled: true, IntervalMinutes: 60,
	}); err != nil {
		t.Fatal(err)
	}
	svc.fetchDueSources(ctx)
	<-done
	if n := syncs.Load(); n != 1 {
		t.Fatalf("synced %d times after a fetch, want 1", n)
	}

	// One rejected line makes the fetch an error, but the good lines were
	// imported: their pools still need the sync.
	if _, err := sourceRepo.Create(ctx, models.CreateProxySourceRequest{
		Name: "partly bad", URL: serveList(t, "203.0.113.22:8080\n"+strings.Repeat("a", 300)+":8080\n"),
		Protocol: "http", Enabled: true, IntervalMinutes: 60,
	}); err != nil {
		t.Fatal(err)
	}
	svc.fetchDueSources(ctx)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("partly rejected fetch imported rows but did not sync pools")
	}
}

// TestFetchAndImportReportsRejectedRows: rows the DB refuses must surface as
// a fetch error, while the good rows are still saved.
func TestFetchAndImportReportsRejectedRows(t *testing.T) {
	ctx := context.Background()
	svc, sourceRepo := newFetchTestService(t)
	list := "203.0.113.21:8080\n" + strings.Repeat("a", 300) + ":8080\n"
	src, err := sourceRepo.Create(ctx, models.CreateProxySourceRequest{
		Name: "list", URL: serveList(t, list), Protocol: "http", Enabled: true, IntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}

	imported, total, err := svc.fetchAndImport(ctx, src)
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("err = %v, want a '1 of 2 proxies' rejection", err)
	}
	if imported != 1 || total != 2 {
		t.Fatalf("imported=%d total=%d, want 1 and 2", imported, total)
	}
}
