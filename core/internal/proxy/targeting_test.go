package proxy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// fakeTargeter is a test provider whose Apply rewrites one part of the
// upstream so the fake upstream proxy can tell which target it got.
type fakeTargeter struct {
	id    string
	keys  []string
	apply func(cfg map[string]string, u providers.Upstream, t providers.Target) providers.Upstream
}

func (f *fakeTargeter) Info() providers.Info                                     { return providers.Info{ID: f.id, Name: f.id} }
func (f *fakeTargeter) Validate(json.RawMessage) error                           { return nil }
func (f *fakeTargeter) Fetch(context.Context, json.RawMessage) ([]string, error) { return nil, nil }
func (f *fakeTargeter) Targeting(raw json.RawMessage) (*providers.Targeting, error) {
	var cfg map[string]string
	_ = json.Unmarshal(raw, &cfg)
	return &providers.Targeting{
		Keys:   f.keys,
		MaxTTL: 24 * time.Hour,
		Apply: func(u providers.Upstream, t providers.Target) (providers.Upstream, error) {
			return f.apply(cfg, u, t), nil
		},
	}, nil
}

func init() {
	providers.Register(&fakeTargeter{id: "zz-a", keys: []string{providers.KeyCountry, providers.KeySession, providers.KeyTTL},
		apply: func(cfg map[string]string, u providers.Upstream, t providers.Target) providers.Upstream {
			u.Username = u.Username + "|" + t.Country + "|" + t.Session + cfg["suffix"]
			return u
		}})
	providers.Register(&fakeTargeter{id: "zz-b", keys: []string{providers.KeyCountry, providers.KeyCity},
		apply: func(_ map[string]string, u providers.Upstream, t providers.Target) providers.Upstream {
			u.Password = u.Password + "|" + t.Country + "|" + t.City
			return u
		}})
	providers.Register(&fakeTargeter{id: "zz-addr", keys: []string{providers.KeyCountry},
		apply: func(cfg map[string]string, u providers.Upstream, t providers.Target) providers.Upstream {
			u.Address = cfg["alt"]
			return u
		}})
}

// fakeUpstream is an HTTP proxy that records the credentials it was given
// and echoes them back in the response body.
type fakeUpstream struct {
	srv   *httptest.Server
	mu    sync.Mutex
	auths []string
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	f := &fakeUpstream{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic "))
		f.mu.Lock()
		f.auths = append(f.auths, string(raw))
		f.mu.Unlock()
		if r.Method == http.MethodConnect {
			if strings.Contains(string(raw), "|nowhere|") { // a target the provider can't serve
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			conn, buf, _ := w.(http.Hijacker).Hijack()
			buf.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
			buf.Flush()
			conn.Close()
			return
		}
		io.WriteString(w, string(raw))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeUpstream) addr() string { return strings.TrimPrefix(f.srv.URL, "http://") }

func (f *fakeUpstream) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

type targetEnv struct {
	t   *testing.T
	db  *database.DB
	ctx context.Context
}

func newTargetEnv(t *testing.T) *targetEnv {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return &targetEnv{t: t, db: db, ctx: ctx}
}

func (e *targetEnv) source(provider, cfg string) int {
	var id int
	if err := e.db.Pool.QueryRow(e.ctx, `INSERT INTO proxy_sources (name, url, protocol, provider, provider_config)
		VALUES ($1, '', 'http', $1, $2) RETURNING id`, provider, cfg).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// proxy inserts an active http proxy; sourceID 0 means a plain list proxy.
func (e *targetEnv) proxy(addr string, sourceID int) int {
	var src *int
	if sourceID > 0 {
		src = &sourceID
	}
	var id int
	if err := e.db.Pool.QueryRow(e.ctx, `INSERT INTO proxies (address, protocol, username, password, status, source_id)
		VALUES ($1, 'http', 'u', 'pw', 'active', $2) RETURNING id`, addr, src).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *targetEnv) pool(def *models.PoolTarget, proxyIDs ...int) models.ProxyPool {
	var id int
	if err := e.db.Pool.QueryRow(e.ctx, `INSERT INTO proxy_pools (name, rotation_method) VALUES ('p', 'roundrobin') RETURNING id`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	for _, pid := range proxyIDs {
		if _, err := e.db.Pool.Exec(e.ctx, `INSERT INTO pool_proxies (pool_id, proxy_id) VALUES ($1, $2)`, id, pid); err != nil {
			e.t.Fatal(err)
		}
	}
	return models.ProxyPool{ID: id, RotationMethod: "roundrobin", StickCount: 1, DefaultTarget: def}
}

func (e *targetEnv) chain(pools ...models.ProxyPool) *PoolChain {
	c := NewPoolChain(e.db, pools, 3, 7, logger.New("error"))
	c.Refresh(e.ctx)
	return c
}

func send(c *PoolChain, target providers.Target) (string, error) {
	ctx := context.Background()
	if !target.IsZero() {
		ctx = context.WithValue(ctx, TargetContextKey, target)
	}
	resp, _, _, err := c.SendWithRetry(httptest.NewRequest("GET", "http://example.test/", nil), ctx, &models.RotationSettings{Timeout: 5}, nil, logger.New("error"))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

func TestTargetingPicksCapableProxies(t *testing.T) {
	e := newTargetEnv(t)
	upA, upB := newFakeUpstream(t), newFakeUpstream(t)
	a := e.proxy(upA.addr(), e.source("zz-a", `{}`))
	b := e.proxy(upB.addr(), e.source("zz-b", `{}`))
	c := e.chain(e.pool(nil, a, b))

	for range 4 {
		if _, err := send(c, providers.Target{Country: "us"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(upA.seen()) == 0 || len(upB.seen()) == 0 {
		t.Errorf("country-only target must rotate over both: A %v B %v", upA.seen(), upB.seen())
	}
	before := len(upA.seen())
	for range 3 {
		got, err := send(c, providers.Target{Country: "fr", City: "paris"})
		if err != nil || got != "u:pw|fr|paris" {
			t.Errorf("city target = %q, %v", got, err)
		}
	}
	if len(upA.seen()) != before {
		t.Error("A doesn't support city and must not be used")
	}
	if p := c.selectors[0].proxies[0]; *p.Username != "u" || *p.Password != "pw" {
		t.Errorf("stored proxy was modified: %q/%q", *p.Username, *p.Password)
	}
}

func TestTargetingReportsMissingKeys(t *testing.T) {
	e := newTargetEnv(t)
	up, upB := newFakeUpstream(t), newFakeUpstream(t)
	a := e.proxy(up.addr(), e.source("zz-a", `{}`))
	b := e.proxy(upB.addr(), e.source("zz-b", `{}`))
	c := e.chain(e.pool(nil, a, b))

	_, err := send(c, providers.Target{Session: "x", TTL: 48 * time.Hour})
	var te *TargetError
	if !errors.As(err, &te) || !strings.Contains(err.Error(), "ttl") {
		t.Fatalf("ttl over max: %v", err)
	}
	onlyA := e.chain(e.pool(nil, a))
	_, err = send(onlyA, providers.Target{Country: "fr", City: "paris"})
	if !errors.As(err, &te) || err.Error() != "no proxy in your pools supports: city" {
		t.Fatalf("city on A: %v", err)
	}
	if len(up.seen())+len(upB.seen()) != 0 {
		t.Errorf("no request may leave: %v %v", up.seen(), upB.seen())
	}
}

func TestTargetingFallsBackToCapablePool(t *testing.T) {
	e := newTargetEnv(t)
	plain, upA := newFakeUpstream(t), newFakeUpstream(t)
	main := e.pool(nil, e.proxy(plain.addr(), 0))
	fallback := e.pool(nil, e.proxy(upA.addr(), e.source("zz-a", `{}`)))
	c := e.chain(main, fallback)

	if got, err := send(c, providers.Target{Country: "us", Session: "s1"}); err != nil || got != "u|us|s1:pw" {
		t.Fatalf("targeted = %q, %v", got, err)
	}
	if got, err := send(c, providers.Target{}); err != nil || got != "u:pw" {
		t.Fatalf("untargeted = %q, %v", got, err)
	}
	if n := len(plain.seen()); n != 1 {
		t.Errorf("plain proxy served %d requests, want only the untargeted one", n)
	}
}

func TestTargetingRewritesAddress(t *testing.T) {
	e := newTargetEnv(t)
	stored, alt := newFakeUpstream(t), newFakeUpstream(t)
	p := e.proxy(stored.addr(), e.source("zz-addr", fmt.Sprintf(`{"alt":%q}`, alt.addr())))
	c := e.chain(e.pool(nil, p))
	if _, err := send(c, providers.Target{Country: "de"}); err != nil {
		t.Fatal(err)
	}
	if len(stored.seen()) != 0 || len(alt.seen()) != 1 {
		t.Errorf("stored %v alt %v: the rewritten address must be dialed", stored.seen(), alt.seen())
	}
}

func TestPoolDefaultTargetRestrictsUntargeted(t *testing.T) {
	e := newTargetEnv(t)
	plain, upA := newFakeUpstream(t), newFakeUpstream(t)
	c := e.chain(e.pool(&models.PoolTarget{Country: "us"}, e.proxy(plain.addr(), 0), e.proxy(upA.addr(), e.source("zz-a", `{}`))))
	for range 4 {
		if got, err := send(c, providers.Target{}); err != nil || got != "u|us|:pw" {
			t.Fatalf("default target = %q, %v", got, err)
		}
	}
	if len(plain.seen()) != 0 {
		t.Error("a pool with a default target must use only targetable proxies")
	}
}

func TestTargetingConcurrentTargets(t *testing.T) {
	e := newTargetEnv(t)
	up := newFakeUpstream(t)
	c := e.chain(e.pool(nil, e.proxy(up.addr(), e.source("zz-a", `{}`))))
	var wg sync.WaitGroup
	for i := range 50 {
		country := []string{"us", "de"}[i%2]
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := send(c, providers.Target{Country: country})
			if err != nil || got != "u|"+country+"|:pw" {
				t.Errorf("%s: got %q, %v", country, got, err)
			}
		}()
	}
	wg.Wait()
}

func TestTargetingPicksUpConfigChange(t *testing.T) {
	e := newTargetEnv(t)
	up := newFakeUpstream(t)
	src := e.source("zz-a", `{"suffix":"-v1"}`)
	c := e.chain(e.pool(nil, e.proxy(up.addr(), src)))
	if got, _ := send(c, providers.Target{Country: "us"}); got != "u|us|-v1:pw" {
		t.Fatalf("before = %q", got)
	}
	if _, err := e.db.Pool.Exec(e.ctx, `UPDATE proxy_sources SET provider_config = '{"suffix":"-v2"}' WHERE id = $1`, src); err != nil {
		t.Fatal(err)
	}
	c.Refresh(e.ctx)
	if got, _ := send(c, providers.Target{Country: "us"}); got != "u|us|-v2:pw" {
		t.Fatalf("after refresh = %q", got)
	}
}

func TestTargetingConnect(t *testing.T) {
	e := newTargetEnv(t)
	up := newFakeUpstream(t)
	c := e.chain(e.pool(nil, e.proxy(up.addr(), e.source("zz-a", `{}`))))
	ctx := context.WithValue(context.Background(), TargetContextKey, providers.Target{Country: "jp", Session: "k"})
	conn, _, _, err := c.ConnectWithRetry("example.test:443", ctx, &models.RotationSettings{Timeout: 5}, nil, logger.New("error"))
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if got := up.seen(); len(got) != 1 || got[0] != "u|jp|k:pw" {
		t.Errorf("CONNECT auth = %v", got)
	}
}

func TestRejectedTargetKeepsGatewayForOtherTraffic(t *testing.T) {
	e := newTargetEnv(t)
	up := newFakeUpstream(t)
	c := e.chain(e.pool(nil, e.proxy(up.addr(), e.source("zz-a", `{}`))))
	rs := &models.RotationSettings{Timeout: 5}
	bad := context.WithValue(context.Background(), TargetContextKey, providers.Target{Country: "nowhere"})
	for i := 0; i < chainFailureThreshold+1; i++ {
		if _, _, _, err := c.ConnectWithRetry("example.test:443", bad, rs, nil, logger.New("error")); err == nil {
			t.Fatal("the upstream rejects this target")
		}
	}
	conn, _, _, err := c.ConnectWithRetry("example.test:443", context.Background(), rs, nil, logger.New("error"))
	if err != nil {
		t.Fatalf("untargeted CONNECT after rejected targets: %v", err)
	}
	conn.Close()
}
