package services

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/proxy"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

type poolEnv struct {
	db        *database.DB
	poolRepo  *repository.PoolRepository
	proxyRepo *repository.ProxyRepository
	checker   *proxy.HealthChecker
	poolID    int
}

// newPoolEnv migrates an isolated schema and creates one enabled pool.
func newPoolEnv(t *testing.T) *poolEnv {
	t.Helper()
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	env := &poolEnv{db: db, poolRepo: repository.NewPoolRepository(db), proxyRepo: repository.NewProxyRepository(db)}
	env.checker = proxy.NewHealthChecker(env.proxyRepo, repository.NewSettingsRepository(db), proxy.NewUsageTracker(env.proxyRepo), logger.New("error"))
	p, err := env.poolRepo.Create(ctx, models.CreatePoolRequest{Name: "p", RotationMethod: "random", StickCount: 1, Enabled: true, SyncMode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	env.poolID = p.ID
	return env
}

// addProxy inserts a proxy with the given status and puts it in the pool.
func (e *poolEnv) addProxy(t *testing.T, addr, status string) int {
	t.Helper()
	var id int
	if err := e.db.Pool.QueryRow(context.Background(),
		`INSERT INTO proxies (address, protocol, status) VALUES ($1, 'http', $2) RETURNING id`, addr, status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := e.poolRepo.AddProxies(context.Background(), e.poolID, []int{id}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *poolEnv) status(t *testing.T, id int) (string, int64) {
	t.Helper()
	var s string
	var f int64
	if err := e.db.Pool.QueryRow(context.Background(), `SELECT status, failed_requests FROM proxies WHERE id = $1`, id).Scan(&s, &f); err != nil {
		t.Fatal(err)
	}
	return s, f
}

func deadAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := l.Addr().String()
	l.Close()
	return a
}

// A scheduled pool check is background work: one miss must not take a working
// proxy out of rotation (the 3-consecutive-failures rule applies).
func TestScheduledPoolCheckKeepsProxyAfterOneMiss(t *testing.T) {
	env := newPoolEnv(t)
	id := env.addProxy(t, deadAddr(t), "active")
	ps := NewPoolService(env.poolRepo, env.proxyRepo, env.checker, logger.New("error"))

	if _, err := ps.HealthCheckPool(context.Background(), env.poolID, "http://127.0.0.1:9/", 2); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		s, f := env.status(t, id)
		if f >= 1 || s != "active" {
			if s != "active" {
				t.Fatalf("after one missed scheduled check: status %q, want active", s)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("check result never recorded (status %q, failed %d)", s, f)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Pool checks follow the Health Check settings: a 204 is a failure when the
// expected status is 200 (the old pool check accepted any 200-399).
func TestPoolCheckFollowsHealthSettings(t *testing.T) {
	env := newPoolEnv(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent) // a forward proxy answering every request with 204
	}))
	defer upstream.Close()
	env.addProxy(t, strings.TrimPrefix(upstream.URL, "http://"), "active")
	ps := NewPoolService(env.poolRepo, env.proxyRepo, env.checker, logger.New("error"))

	res, err := ps.HealthCheckPoolWithProgress(context.Background(), env.poolID, "http://example.test/", 2, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Active != 0 || res.Failed != 1 || res.Results[0].Error == nil || !strings.Contains(*res.Results[0].Error, "expected 200") {
		t.Fatalf("result = %+v, want one failure for status 204", res.Results)
	}
}

// A pool whose scheduled check is still running must not start another one,
// even when its interval has passed.
func TestScheduledCheckDoesNotOverlap(t *testing.T) {
	ps := NewPoolService(nil, nil, nil, logger.New("error"))
	if !ps.claimRun(7, "*/1 * * * *") {
		t.Fatal("first run not claimed")
	}
	ps.mu.Lock()
	ps.lastCronRun[7] = time.Now().Add(-time.Hour) // interval long past
	ps.mu.Unlock()
	if ps.claimRun(7, "*/1 * * * *") {
		t.Fatal("second run claimed while the first is still running")
	}
	ps.finishRun(7)
	if !ps.claimRun(7, "*/1 * * * *") {
		t.Fatal("run not claimed after the previous one finished")
	}
}
