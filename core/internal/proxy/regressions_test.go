package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func fixedPool(ps ...*models.Proxy) *PoolSelector {
	return &PoolSelector{method: "roundrobin", proxies: ps}
}

// Every rotation method must hand a retry a proxy that was not tried yet, and
// say so when there is none.
func TestSelectSkipsTriedProxies(t *testing.T) {
	var ps []*models.Proxy
	for id := 1; id <= 30; id++ {
		ps = append(ps, &models.Proxy{ID: id})
	}
	rs := &models.RotationSettings{}
	random, rr := NewRandomSelector(nil, rs), NewRoundRobinSelector(nil, rs)
	least, timed := NewLeastConnectionsSelector(nil, rs), NewTimeBasedSelector(nil, rs, 3600)
	random.proxies, rr.proxies, least.proxies, timed.proxies = ps, ps, ps, ps
	type selecter interface {
		Select(context.Context, map[int]bool) (*models.Proxy, error)
	}
	for name, sel := range map[string]selecter{
		"random": random, "roundrobin": rr, "least": least, "time": timed,
		"pool random": &PoolSelector{method: "random", proxies: ps},
		"pool rr":     &PoolSelector{method: "roundrobin", proxies: ps},
		"pool stick":  &PoolSelector{method: "stick", stick: 1000, proxies: ps},
	} {
		tried := map[int]bool{}
		for range ps {
			p, err := sel.Select(context.Background(), tried)
			if err != nil || tried[p.ID] {
				t.Fatalf("%s: %v %v after %d tried", name, p, err, len(tried))
			}
			tried[p.ID] = true
		}
		if p, err := sel.Select(context.Background(), tried); err == nil {
			t.Errorf("%s: got %d with every proxy tried", name, p.ID)
		}
	}
}

// A retry must not move other requests off the sticky proxy.
func TestStickyProxySurvivesRetry(t *testing.T) {
	ps := &PoolSelector{method: "stick", stick: 100, proxies: []*models.Proxy{{ID: 1}, {ID: 2}}}
	for _, c := range []struct {
		tried map[int]bool
		want  int
	}{{nil, 1}, {map[int]bool{1: true}, 2}, {nil, 1}} {
		if p, err := ps.Select(context.Background(), c.tried); err != nil || p.ID != c.want {
			t.Fatalf("tried %v: got %v %v, want %d", c.tried, p, err, c.want)
		}
	}
}

// Requests that arrive while a pool is first loaded wait for the list, and a
// list that went stale while nobody used the pool is loaded again.
func TestPoolSelectorEnsureFresh(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	pool, err := repository.NewPoolRepository(db).Create(ctx, models.CreatePoolRequest{Name: "p", RotationMethod: "roundrobin", Enabled: true, SyncMode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(addr string) {
		id := insertTestProxyWithProtocol(t, db.Pool, addr, "http", "active")
		if _, err := db.Pool.Exec(ctx, `INSERT INTO pool_proxies (pool_id, proxy_id) VALUES ($1, $2)`, pool.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	add("a.invalid:1")
	ps := NewPoolSelector(db, *pool)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := ps.ensureFresh(ctx); err != nil || !ps.HasActive() {
				t.Errorf("empty list after ensureFresh: %v", err)
			}
		})
	}
	wg.Wait()

	add("b.invalid:1")
	ps.ensureFresh(ctx) //nolint:errcheck
	if len(ps.proxies) != 1 {
		t.Fatal("a fresh list was read again")
	}
	ps.loadedAt = time.Now().Add(-time.Hour)
	if err := ps.ensureFresh(ctx); err != nil || len(ps.proxies) != 2 {
		t.Fatalf("stale list kept: %d proxies, %v", len(ps.proxies), err)
	}
}

// New rotation settings saved while no proxy is live apply once one is, and a
// deleted proxy is never kept as the last resort.
func TestReloadSettingsWithoutLiveProxies(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	proxies, settings := repository.NewProxyRepository(db), repository.NewSettingsRepository(db)
	gone := insertTestProxyWithProtocol(t, db.Pool, "gone.invalid:1", "http", "active")
	kept := insertTestProxyWithProtocol(t, db.Pool, "kept.invalid:1", "http", "active")
	s, err := New(0, logger.New("error"), db, proxies, repository.NewPoolRepository(db), repository.NewUserRepository(db), settings)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown(ctx) //nolint:errcheck

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE proxies SET status = 'failed'`)
	exec(`DELETE FROM proxies WHERE id = $1`, gone)
	if err := s.getSelector().Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if p, err := s.getSelector().Select(ctx, nil); err != nil || p.ID != kept {
			t.Fatalf("got %v %v, want the proxy that still exists", p, err)
		}
	}

	all, err := settings.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all.Rotation.Method = "roundrobin"
	if err := settings.UpdateAll(ctx, all); err != nil {
		t.Fatal(err)
	}
	if err := s.ReloadSettings(ctx); err == nil || !s.reloadPending.Load() {
		t.Fatalf("err=%v pending=%v, want the reload left pending", err, s.reloadPending.Load())
	}
	exec(`UPDATE proxies SET status = 'active'`)
	if err := s.ReloadSettings(ctx); err != nil || s.reloadPending.Load() {
		t.Fatalf("err=%v pending=%v", err, s.reloadPending.Load())
	}
	if _, ok := s.getSelector().(*RoundRobinSelector); !ok {
		t.Fatalf("selector is %T", s.getSelector())
	}
}

// respondVia serves one request whose upstream answer comes from site.
func respondVia(t *testing.T, site http.HandlerFunc) *http.Response {
	t.Helper()
	up := httptest.NewServer(site)
	t.Cleanup(up.Close)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		resp, err := http.Get(up.URL)
		if err != nil {
			t.Error(err)
			return
		}
		copyResponse(w, resp)
	}))
	t.Cleanup(front.Close)
	resp, err := http.Get(front.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestCutResponseIsNotPassedOnAsComplete(t *testing.T) {
	resp := respondVia(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "half")
		http.NewResponseController(w).Flush() //nolint:errcheck
		panic(http.ErrAbortHandler)
	})
	if b, err := io.ReadAll(resp.Body); err == nil {
		t.Fatalf("read %q without an error", b)
	}
}

func TestStreamedResponseArrivesAtOnce(t *testing.T) {
	release := make(chan struct{})
	resp := respondVia(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: 1\n")
		http.NewResponseController(w).Flush() //nolint:errcheck
		<-release
	})
	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(resp.Body).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != "data: 1\n" {
			t.Errorf("got %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Error("the first event did not arrive while the stream was open")
	}
	close(release)
}

// A check that was called off says nothing about the proxy.
func TestCancelledCheckKeepsStatus(t *testing.T) {
	db := openTestDB(t)
	id := insertTestProxy(t, db.Pool, silentListener(t), "active")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var addr string
	if err := db.Pool.QueryRow(context.Background(), `SELECT address FROM proxies WHERE id = $1`, id).Scan(&addr); err != nil {
		t.Fatal(err)
	}
	h := newTestHealthChecker(t, db)
	h.setSettings(&models.HealthCheckSettings{Timeout: 5, Workers: 1, Status: 200})
	if _, err := h.checkProxy(ctx, &models.Proxy{ID: id, Address: addr, Protocol: "http"}, "http://example.invalid/", true); err == nil {
		t.Fatal("want an error for an unfinished check")
	}
	time.Sleep(200 * time.Millisecond) // results are stored in the background
	if row := readProxyRow(t, db.Pool, id); row.Status != "active" || row.FailedRequests != 0 {
		t.Fatalf("stored %+v", row)
	}
}

// With the database down a valid client must not be told its password is wrong.
func TestAuthDatabaseErrorIsNot407(t *testing.T) {
	db := openMigratedTestDB(t)
	users := repository.NewUserRepository(db)
	m := NewUserAuthMiddleware(users, repository.NewPoolRepository(db), db, nil, &models.RotationSettings{}, logger.New("error"))
	for _, name := range []string{"alice", "alice-country-us"} {
		if _, resp := m.HandleRequest(proxyAuthReq(name, "pw-123456")); resp == nil || resp.StatusCode != http.StatusProxyAuthRequired {
			t.Fatalf("%s unknown: %v, want 407", name, resp)
		}
	}
	db.Pool.Close()
	for _, name := range []string{"alice", "alice-country-us"} {
		if _, resp := m.HandleRequest(proxyAuthReq(name, "pw-123456")); resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s with the database down: %v, want 503", name, resp)
		}
	}
}

func TestRequestHeadersSentUpstream(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.invalid/", nil)
	r.Header.Set("Proxy-Connection", "keep-alive")
	r.Header.Set("Trailer", "X")
	(&UpstreamProxyHandler{}).removeHopByHopHeaders(r)
	if len(r.Header["Proxy-Connection"]) != 0 || len(r.Header["Trailer"]) != 0 {
		t.Errorf("hop-by-hop headers left: %v", r.Header)
	}
	if ua, ok := r.Header["User-Agent"]; !ok || ua[0] != "" {
		t.Errorf("User-Agent = %q, want it set empty so none is added", ua)
	}
}

// Fallback on with 0 retries must still try one proxy.
func TestZeroFallbackRetriesStillTriesOnce(t *testing.T) {
	e := newFailureEnv(t, "127.0.0.1:1")
	e.h.setSettings(&models.RotationSettings{Timeout: 5, Retries: 1, Fallback: true})
	e.send(context.Background(), http.MethodGet, false)
	e.want(t, 1, 1, "active")
}
