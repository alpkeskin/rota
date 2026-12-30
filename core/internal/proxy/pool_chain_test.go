package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// newChainTo builds a one-pool chain whose only proxy is addr.
func newChainTo(addr string, maxRetry int) *PoolChain {
	sel := &PoolSelector{method: "roundrobin", proxies: []*models.Proxy{{ID: 1, Address: addr, Protocol: "http"}}}
	return &PoolChain{selectors: []*PoolSelector{sel}, logger: logger.New("error"), maxRetry: maxRetry, failCounts: map[int]int{}}
}

// TestPoolChainReusesUpstreamConnections: each request must not open (and
// then leave idle for 90s) its own connection to the upstream proxy.
func TestPoolChainReusesUpstreamConnections(t *testing.T) {
	var conns atomic.Int32
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	upstream.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	upstream.Start()
	defer upstream.Close()

	chain := newChainTo(strings.TrimPrefix(upstream.URL, "http://"), 1)
	for range 3 {
		req := httptest.NewRequest("GET", "http://example.test/", nil)
		resp, _, _, err := chain.SendWithRetry(req, context.Background(), &models.RotationSettings{Timeout: 5}, nil, logger.New("error"))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("3 requests opened %d upstream connections, want 1", n)
	}
}

// TestPoolChainRetriesOnlyUnreadBodies: a request body is a one-shot stream.
// If a proxy failed before reading it, the next proxy gets the whole body; if
// it was already consumed, retrying would send it empty and blame the next
// proxy for a local error, so the chain stops instead.
func TestPoolChainRetriesOnlyUnreadBodies(t *testing.T) {
	var gotBody atomic.Value
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody.Store(string(b))
	}))
	defer good.Close()
	eater := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	defer eater.Close()
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()

	// send runs the chain inside a real server handler, so the body is a real
	// server request body (closed by the transport after a failed attempt).
	send := func(first string) (status int, chain *PoolChain) {
		gotBody.Store("")
		sel := &PoolSelector{method: "roundrobin", proxies: []*models.Proxy{
			{ID: 1, Address: first, Protocol: "http"},
			{ID: 2, Address: strings.TrimPrefix(good.URL, "http://"), Protocol: "http"},
		}}
		chain = &PoolChain{selectors: []*PoolSelector{sel}, logger: logger.New("error"), maxRetry: 2, failCounts: map[int]int{}}
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.URL, _ = r.URL.Parse("http://example.test/")
			resp, _, _, err := chain.SendWithRetry(r, r.Context(), &models.RotationSettings{Timeout: 5}, nil, logger.New("error"))
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			resp.Body.Close()
		}))
		defer front.Close()
		resp, err := http.Post(front.URL, "text/plain", strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode, chain
	}

	if code, _ := send(deadAddr); code != 200 || gotBody.Load() != "payload" {
		t.Fatalf("dead first proxy: status=%d body=%q, want retry with full body", code, gotBody.Load())
	}
	code, chain := send(strings.TrimPrefix(eater.URL, "http://"))
	if code != http.StatusBadGateway || chain.failCounts[2] != 0 {
		t.Fatalf("body-eating proxy: status=%d proxy2 failures=%d, want 502 and proxy 2 untouched", code, chain.failCounts[2])
	}
}

// An empty pool must give a readable error, not "%!w(<nil>)".
func TestPoolChainEmptyPoolError(t *testing.T) {
	chain := newPoolChain([]*PoolSelector{{method: "roundrobin"}}, 1, 1, logger.New("error"))
	_, _, _, err := chain.ConnectWithRetry("example.test:443", context.Background(), nil, nil, logger.New("error"))
	if err == nil || err.Error() != "no proxy available: no untried proxies available across all pools" {
		t.Fatalf("got %v", err)
	}
}
