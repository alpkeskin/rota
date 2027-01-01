package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

type fixedSelector struct{ p *models.Proxy }

func (s fixedSelector) Select(context.Context, map[int]bool) (*models.Proxy, error) { return s.p, nil }
func (s fixedSelector) Refresh(context.Context) error                               { return nil }

// failureEnv serves requests through one stored proxy, by pool or globally.
type failureEnv struct {
	db *database.DB
	h  *UpstreamProxyHandler
	p  *models.Proxy
}

func newFailureEnv(t *testing.T, addr string) *failureEnv {
	t.Helper()
	log := logger.New("error")
	db := database.NewFromPool(dbtest.Pool(t), log)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := &models.Proxy{ID: insertTestProxy(t, db.Pool, addr, "active"), Address: addr, Protocol: "http"}
	rs := &models.RotationSettings{Timeout: 5, Retries: 1, Fallback: true, FallbackMaxRetries: 1}
	return &failureEnv{db: db, p: p, h: NewUpstreamProxyHandler(fixedSelector{p}, NewUsageTracker(repository.NewProxyRepository(db)), rs, log)}
}

func (e *failureEnv) send(ctx context.Context, method string, pooled bool) int {
	if pooled {
		sel := &PoolSelector{method: "roundrobin", proxies: []*models.Proxy{e.p}}
		sel.targeting = map[int]*providers.Targeting{e.p.ID: {
			Keys:  []string{providers.KeyCountry},
			Apply: func(u providers.Upstream, _ providers.Target) (providers.Upstream, error) { return u, nil },
		}}
		ctx = context.WithValue(ctx, UserChainContextKey, newPoolChain([]*PoolSelector{sel}, 1, 1, logger.New("error")))
	}
	r := httptest.NewRequest(method, "http://example.invalid/", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	if method == http.MethodConnect {
		r.Host = "example.invalid:443"
		e.h.HandleConnectRequest(w, r)
	} else {
		e.h.HandleHTTPRequest(w, r)
	}
	return w.Code
}

func (e *failureEnv) want(t *testing.T, logged, requests int, status string) {
	t.Helper()
	var gotLogged, gotRequests, consecutive int
	var gotStatus string
	err := e.db.Pool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM proxy_requests WHERE proxy_id = p.id AND NOT success AND error <> ''),
		       requests, status, failed_requests FROM proxies p WHERE id = $1`, e.p.ID,
	).Scan(&gotLogged, &gotRequests, &gotStatus, &consecutive)
	if err != nil {
		t.Fatal(err)
	}
	if gotLogged != logged || gotRequests != requests || gotStatus != status {
		t.Errorf("logged=%d requests=%d status=%s (consecutive %d), want %d/%d/%s",
			gotLogged, gotRequests, gotStatus, consecutive, logged, requests, status)
	}
}

// Failed pool attempts must be visible in the request log and the success
// rate, but only the pool's health check may take the proxy out of the pool: a
// dead target would otherwise empty it until the next check.
func TestPoolFailuresAreRecorded(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		t.Run(method, func(t *testing.T) {
			e := newFailureEnv(t, "127.0.0.1:1")
			// Old rows can hold a high counter on a live proxy.
			if _, err := e.db.Pool.Exec(context.Background(), `UPDATE proxies SET failed_requests = 7`); err != nil {
				t.Fatal(err)
			}
			for range 4 {
				if code := e.send(context.Background(), method, true); code != http.StatusBadGateway {
					t.Fatalf("status %d, want 502", code)
				}
			}
			e.want(t, 4, 4, "active")
		})
	}
}

// A provider refusing one target says nothing about the gateway: the attempt
// is logged and leaves the gateway's numbers alone.
func TestTargetedPoolFailuresAreOnlyLogged(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		t.Run(method, func(t *testing.T) {
			e := newFailureEnv(t, "127.0.0.1:1")
			ctx := context.WithValue(context.Background(), TargetContextKey, providers.Target{Country: "us"})
			if code := e.send(ctx, method, true); code != http.StatusBadGateway {
				t.Fatalf("status %d, want 502", code)
			}
			e.want(t, 1, 0, "active")
		})
	}
}

// The global path keeps its rule: 3 failures in a row mark the proxy failed.
func TestGlobalFailuresStillMarkFailed(t *testing.T) {
	e := newFailureEnv(t, "127.0.0.1:1")
	for range 3 {
		e.send(context.Background(), http.MethodGet, false)
	}
	e.want(t, 3, 3, "failed")
}

// A client that hangs up is not the proxy's failure, on either path.
func TestClientAbortDoesNotBlameProxy(t *testing.T) {
	stop := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(stop)
	for name, pooled := range map[string]bool{"pool": true, "global": false} {
		t.Run(name, func(t *testing.T) {
			e := newFailureEnv(t, strings.TrimPrefix(slow.URL, "http://"))
			for range 3 {
				ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
				e.send(ctx, http.MethodGet, pooled)
				cancel()
			}
			e.want(t, 0, 0, "active")
		})
	}
}

// Failed attempts have no response time and must not pull the average down.
func TestFailuresDoNotLowerAverageResponseTime(t *testing.T) {
	e := newFailureEnv(t, "127.0.0.1:1")
	rec := RequestRecord{ProxyID: e.p.ID, Method: "GET", Success: true, StatusCode: 200, ResponseTime: 100, Timestamp: time.Now()}
	if err := e.h.tracker.RecordRequest(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	e.send(context.Background(), http.MethodGet, true)
	stats, err := repository.NewDashboardRepository(e.db).GetStats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Yesterday has no requests, so the delta is today's average.
	if stats.ResponseTimeDelta != 100 {
		t.Errorf("average response time %d ms, want 100", stats.ResponseTimeDelta)
	}
}

type sequenceSelector struct {
	proxies []*models.Proxy
	next    int
}

func (s *sequenceSelector) Select(context.Context, map[int]bool) (*models.Proxy, error) {
	p := s.proxies[s.next%len(s.proxies)]
	s.next++
	return p, nil
}
func (s *sequenceSelector) Refresh(context.Context) error { return nil }

// The proxy that answers is not charged for the time an earlier one wasted.
func TestResponseTimeExcludesFailedAttempts(t *testing.T) {
	const wasted = 600 * time.Millisecond
	slowDead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(wasted)
		panic(http.ErrAbortHandler) // closes the connection without an answer
	}))
	defer slowDead.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\nhello")) //nolint:errcheck
		conn.Close()
	}))
	defer good.Close()

	for _, method := range []string{http.MethodGet, http.MethodConnect} {
		for name, pooled := range map[string]bool{"pool": true, "global": false} {
			t.Run(method+" "+name, func(t *testing.T) {
				e := newFailureEnv(t, strings.TrimPrefix(slowDead.URL, "http://"))
				goodAddr := strings.TrimPrefix(good.URL, "http://")
				goodID := insertTestProxy(t, e.db.Pool, goodAddr, "active")
				proxies := []*models.Proxy{e.p, {ID: goodID, Address: goodAddr, Protocol: "http"}}
				rs := &models.RotationSettings{Timeout: 5, Retries: 1, Fallback: true, FallbackMaxRetries: 2}
				h := NewUpstreamProxyHandler(&sequenceSelector{proxies: proxies}, e.h.tracker, rs, logger.New("error"))
				chain := newPoolChain([]*PoolSelector{{method: "roundrobin", proxies: proxies}}, 2, 1, logger.New("error"))

				front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if pooled {
						r = r.WithContext(context.WithValue(r.Context(), UserChainContextKey, chain))
					}
					if r.Method == http.MethodConnect {
						h.HandleConnectRequest(w, r)
					} else {
						h.HandleHTTPRequest(w, r)
					}
				}))
				defer front.Close()
				conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
				if err != nil {
					t.Fatal(err)
				}
				target := "http://example.invalid/"
				if method == http.MethodConnect {
					target = "example.invalid:443"
				}
				fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: example.invalid\r\nConnection: close\r\n\r\n", method, target)
				conn.SetReadDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
				io.ReadAll(conn)                                       //nolint:errcheck
				conn.Close()                                           // ends the tunnel, which writes the row

				// The row is written after the tunnel ends, so wait for it.
				var ms, failed int
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					err = e.db.Pool.QueryRow(context.Background(),
						`SELECT response_time, (SELECT count(*) FROM proxy_requests WHERE proxy_id = $2 AND NOT success)
						 FROM proxy_requests WHERE proxy_id = $1 AND success`, goodID, e.p.ID).Scan(&ms, &failed)
					if err == nil || time.Now().After(deadline) {
						break
					}
				}
				if err != nil {
					t.Fatalf("no successful request recorded for the good proxy: %v", err)
				}
				if failed != 1 {
					t.Errorf("failed attempts recorded = %d, want 1", failed)
				}
				if time.Duration(ms)*time.Millisecond >= wasted {
					t.Errorf("response time %dms includes the %v the dead proxy wasted", ms, wasted)
				}
			})
		}
	}
}
