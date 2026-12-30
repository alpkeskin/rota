package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"h12.io/socks"
)

// chainFailureThreshold is the number of consecutive failures a proxy must
// accumulate within a chain before it is evicted from its pool (AUD-11).
const chainFailureThreshold = 3

// PoolChain holds an ordered list of pool selectors for a user:
// index 0 = main pool, index 1..N = fallback pools.
// It refreshes pool selectors periodically and provides the high-level
// SendWithRetry / ConnectWithRetry methods used by the proxy handler.
type PoolChain struct {
	selectors []*PoolSelector
	logger    *logger.Logger
	maxRetry  int // total upstream attempts across all pools
	userID    int // proxy user the chain belongs to (sticky session ids)
	user      string // proxy user's name (requests_per_minute key)
	rpm       int    // proxy user's requests_per_minute, 0 = no limit

	// failCounts tracks consecutive failures per proxy id so a single transient
	// error doesn't evict an otherwise-healthy proxy (AUD-11).
	mu         sync.Mutex
	failCounts map[int]int
}

// NewPoolChain builds a PoolChain from an ordered list of ProxyPool objects.
func NewPoolChain(db *database.DB, pools []models.ProxyPool, maxRetry, userID int, log *logger.Logger) *PoolChain {
	selectors := make([]*PoolSelector, 0, len(pools))
	for _, p := range pools {
		selectors = append(selectors, NewPoolSelector(db, p))
	}
	return newPoolChain(selectors, maxRetry, userID, log)
}

// newPoolChain builds a chain over existing (possibly shared) selectors.
func newPoolChain(selectors []*PoolSelector, maxRetry, userID int, log *logger.Logger) *PoolChain {
	return &PoolChain{
		selectors:  selectors,
		logger:     log,
		maxRetry:   maxRetry,
		userID:     userID,
		failCounts: make(map[int]int),
	}
}

// Refresh reloads all pool selectors (non-blocking goroutine).
func (c *PoolChain) Refresh(ctx context.Context) {
	var wg sync.WaitGroup
	for _, sel := range c.selectors {
		sel := sel
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := sel.Refresh(ctx); err != nil {
				c.logger.Warn("pool selector refresh failed", "pool_id", sel.poolID, "error", err)
			}
		}()
	}
	wg.Wait()
}

// pick is one selection: the stored proxy (stats and failures use its id)
// and the proxy to dial, a rewritten copy when the request is targeted.
type pick struct {
	proxy    *models.Proxy
	dial     *models.Proxy
	selIdx   int
	targeted bool
}

// pickProxy iterates through pool selectors until it finds an active proxy
// that hasn't been tried yet. A pool with a target (the client's, or the
// pool's default) only yields proxies that can serve it. When no pool can,
// the error is a *TargetError naming the keys no proxy supports.
func (c *PoolChain) pickProxy(ctx context.Context, tried map[int]bool) (pick, error) {
	client := TargetFrom(ctx)
	now := time.Now()
	var missing []string
	sawTarget := false
	for i, sel := range c.selectors {
		t := EffectiveTarget(sel.defaultTarget, client, c.userID, sel.poolID, now)
		if t.IsZero() {
			if !sel.HasActive() {
				continue
			}
			// Try up to len(proxies) times to find an untried one in this pool
			for attempt := 0; attempt < 10; attempt++ {
				p, err := sel.Select(ctx)
				if err != nil {
					break
				}
				if !tried[p.ID] {
					return pick{proxy: p, dial: p, selIdx: i}, nil
				}
			}
			continue
		}
		for {
			p, tg, m, err := sel.SelectFor(ctx, t, tried)
			if err != nil {
				if !sawTarget {
					missing = m
				} else {
					missing = slices.DeleteFunc(missing, func(k string) bool { return !slices.Contains(m, k) })
				}
				sawTarget = true
				break
			}
			up, err := tg.Apply(upstreamOf(p), t)
			if err != nil {
				tried[p.ID] = true // this proxy can't render the target; try another
				continue
			}
			dial := *p
			dial.Address = up.Address
			dial.Username = optString(p.Username, up.Username)
			dial.Password = optString(p.Password, up.Password)
			return pick{proxy: p, dial: &dial, selIdx: i, targeted: true}, nil
		}
	}
	if sawTarget {
		return pick{}, &TargetError{Missing: missing}
	}
	return pick{}, fmt.Errorf("no untried proxies available across all pools")
}

// optString keeps a nil credential nil when the rewrite left it empty.
func optString(orig *string, v string) *string {
	if orig == nil && v == "" {
		return nil
	}
	return &v
}

// noProxyError is the error for a pick that found nothing: a target nobody
// can serve when nothing was tried yet, else the last upstream failure.
func noProxyError(pickErr, lastErr error) error {
	var te *TargetError
	if lastErr == nil && errors.As(pickErr, &te) {
		return te
	}
	if lastErr == nil {
		lastErr = pickErr
	}
	return fmt.Errorf("no proxy available: %w", lastErr)
}

// markFailed records a failure for the proxy and only removes it from its pool's
// in-memory list after chainFailureThreshold consecutive failures, so transient
// timeouts don't immediately evict a healthy proxy (AUD-11).
func (c *PoolChain) markFailed(selIdx int, proxyID int) {
	c.mu.Lock()
	c.failCounts[proxyID]++
	count := c.failCounts[proxyID]
	if count >= chainFailureThreshold {
		delete(c.failCounts, proxyID)
	}
	c.mu.Unlock()

	if count < chainFailureThreshold {
		return
	}
	if selIdx >= 0 && selIdx < len(c.selectors) {
		c.selectors[selIdx].RemoveProxy(proxyID)
	}
}

// recordFailure logs a failed attempt (tracker nil = don't record). Only the
// pool's health check decides whether a proxy leaves the pool for longer than
// a refresh: a dead target fails through every proxy and would empty the pool.
// Targeted failures say nothing about the gateway, so they are only logged.
func (pk pick) recordFailure(tracker *UsageTracker, method, url string, start time.Time, err error) {
	if tracker == nil {
		return
	}
	tracker.RecordRequest(context.Background(), RequestRecord{ //nolint:errcheck
		ProxyID:      pk.proxy.ID,
		ProxyAddress: pk.proxy.Address,
		RequestedURL: url,
		Method:       method,
		ErrorMessage: err.Error(),
		Timestamp:    start,
		KeepStatus:   true,
		LogOnly:      pk.targeted,
	})
}

// markSucceeded resets the consecutive-failure counter for a proxy.
func (c *PoolChain) markSucceeded(proxyID int) {
	c.mu.Lock()
	delete(c.failCounts, proxyID)
	c.mu.Unlock()
}

// SendWithRetry attempts to forward an HTTP request through the chain.
// On each attempt it picks the next fresh proxy. If a pool has no active proxies
// it moves to the next pool automatically. The duration is that of the attempt
// that worked, without the time earlier proxies wasted.
func (c *PoolChain) SendWithRetry(
	req *http.Request,
	ctx context.Context,
	rotationSettings *models.RotationSettings,
	tracker *UsageTracker,
	log *logger.Logger,
) (*http.Response, int, time.Duration, error) {
	tried := make(map[int]bool)
	maxAttempts := c.maxRetry
	if maxAttempts <= 0 {
		maxAttempts = 5
	}

	var lastErr error
	canRetry := guardBody(req)
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if lastErr != nil && !canRetry() {
			return nil, 0, 0, fmt.Errorf("request body already sent, not retrying: %w", lastErr)
		}
		pk, err := c.pickProxy(ctx, tried)
		if err != nil {
			return nil, 0, 0, noProxyError(err, lastErr)
		}
		selectedProxy, selIdx := pk.proxy, pk.selIdx
		tried[selectedProxy.ID] = true

		log.Debug("pool chain: trying proxy",
			"attempt", attempt+1,
			"max", maxAttempts,
			"pool_idx", selIdx,
			"proxy", selectedProxy.Address,
			"targeted", pk.targeted,
		)

		var transport *http.Transport
		if pk.targeted {
			transport, err = targetedTransport(pk.dial)
		} else {
			transport, err = GetOrCreateTransport(selectedProxy)
		}
		if err != nil {
			// Transport-build failure is a local/config error, not a proxy fault —
			// do not count it toward eviction (AUD-11).
			lastErr = err
			continue
		}

		timeout := 90
		if rotationSettings != nil && rotationSettings.Timeout > 0 {
			timeout = rotationSettings.Timeout
		}

		client := &http.Client{
			Transport: transport,
			Timeout:   time.Duration(timeout) * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if rotationSettings != nil && !rotationSettings.FollowRedirect {
					return http.ErrUseLastResponse
				}
				if len(via) >= 10 {
					return fmt.Errorf("stopped after 10 redirects")
				}
				return nil
			},
		}

		cloned := req.Clone(ctx)
		cloned.RequestURI = ""

		start := time.Now()
		resp, err := client.Do(cloned)
		took := time.Since(start)
		if err != nil {
			// On a redirect-limit (or similar) error client.Do can return a non-nil
			// response whose body must still be closed to avoid leaking it (AUD-28).
			if resp != nil {
				resp.Body.Close()
			}
			lastErr = fmt.Errorf("proxy %s attempt %d: %w", selectedProxy.Address, attempt+1, err)
			if ctx.Err() != nil {
				return nil, 0, 0, lastErr // the client went away; not the proxy's failure
			}
			pk.recordFailure(tracker, req.Method, req.URL.String(), start, err)
			log.Warn("pool chain: proxy failed", "proxy", selectedProxy.Address, "err", err)
			// A provider refusing one target (a city it can't serve) says
			// nothing about the gateway, so only untargeted failures evict it.
			if !pk.targeted {
				c.markFailed(selIdx, selectedProxy.ID)
			}
			continue
		}

		c.markSucceeded(selectedProxy.ID)
		log.Debug("pool chain: success",
			"proxy", selectedProxy.Address,
			"status", resp.StatusCode,
		)
		return resp, selectedProxy.ID, took, nil
	}

	return nil, 0, 0, fmt.Errorf("all %d attempts failed, last: %w", maxAttempts, lastErr)
}

// ConnectWithRetry establishes a TCP tunnel (HTTPS CONNECT) through the chain.
// The duration is that of the attempt that worked.
func (c *PoolChain) ConnectWithRetry(
	host string,
	ctx context.Context,
	rotationSettings *models.RotationSettings,
	tracker *UsageTracker,
	log *logger.Logger,
) (net.Conn, int, time.Duration, error) {
	tried := make(map[int]bool)
	maxAttempts := c.maxRetry
	if maxAttempts <= 0 {
		maxAttempts = 5
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		pk, err := c.pickProxy(ctx, tried)
		if err != nil {
			return nil, 0, 0, noProxyError(err, lastErr)
		}
		selectedProxy, selIdx := pk.proxy, pk.selIdx
		tried[selectedProxy.ID] = true

		log.Debug("pool chain CONNECT: trying proxy",
			"attempt", attempt+1,
			"proxy", selectedProxy.Address,
			"host", host,
			"targeted", pk.targeted,
		)

		start := time.Now()
		conn, err := connectViaProxyStandalone(pk.dial, host, rotationSettings)
		took := time.Since(start)
		if err != nil {
			lastErr = fmt.Errorf("CONNECT proxy %s attempt %d: %w", selectedProxy.Address, attempt+1, err)
			pk.recordFailure(tracker, http.MethodConnect, "CONNECT://"+host, start, err)
			log.Warn("pool chain CONNECT: failed", "proxy", selectedProxy.Address, "err", err)
			// A provider refusing one target (a city it can't serve) says
			// nothing about the gateway, so only untargeted failures evict it.
			if !pk.targeted {
				c.markFailed(selIdx, selectedProxy.ID)
			}
			continue
		}

		c.markSucceeded(selectedProxy.ID)
		log.Debug("pool chain CONNECT: success", "proxy", selectedProxy.Address, "host", host)
		return conn, selectedProxy.ID, took, nil
	}

	return nil, 0, 0, fmt.Errorf("all %d CONNECT attempts failed, last: %w", maxAttempts, lastErr)
}

// connectViaProxyStandalone is a standalone version of connectViaProxy (no handler receiver needed).
func connectViaProxyStandalone(p *models.Proxy, host string, settings *models.RotationSettings) (net.Conn, error) {
	timeout := 90 * time.Second
	if settings != nil && settings.Timeout > 0 {
		timeout = time.Duration(settings.Timeout) * time.Second
	}
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}

	switch p.Protocol {
	case "socks5":
		return connectViaSocks5(p, host, timeout)
	case "socks4", "socks4a":
		return connectViaSocks4Standalone(p, host, timeout)
	case "http", "https":
		return connectViaHTTPStandalone(p, host, timeout)
	default:
		return nil, fmt.Errorf("unsupported protocol for CONNECT: %s", p.Protocol)
	}
}

// connectViaSocks4Standalone dials host through a SOCKS4/SOCKS4A proxy using the
// h12.io/socks package (the same dialer the HTTP transport path uses). Routing
// socks4 through the x/net SOCKS5 dialer speaks the wrong protocol (AUD-2).
func connectViaSocks4Standalone(p *models.Proxy, host string, timeout time.Duration) (net.Conn, error) {
	// URI format understood by socks.Dial: socks4://[user@]host:port?timeout=30s
	proxyURL := p.Protocol + "://" + p.Address
	if p.Username != nil && *p.Username != "" {
		proxyURL = fmt.Sprintf("%s://%s@%s", p.Protocol, *p.Username, p.Address)
	}
	proxyURL += "?timeout=" + timeout.String()
	conn, err := socks.Dial(proxyURL)("tcp", host)
	if err != nil {
		return nil, fmt.Errorf("socks4 dial %s via %s: %w", host, p.Address, err)
	}
	return conn, nil
}
