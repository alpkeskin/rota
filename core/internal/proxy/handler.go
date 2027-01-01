package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/google/uuid"
)

// UpstreamProxyHandler handles requests with upstream proxy rotation
type UpstreamProxyHandler struct {
	// mu guards selector and settings, which are hot-swapped by
	// Server.ReloadSettings while request goroutines read them (AUD-9).
	mu              sync.RWMutex
	selector        ProxySelector
	settings        *models.RotationSettings
	tracker         *UsageTracker
	logger          *logger.Logger
	removeUnhealthy bool
}

// getSettings returns the current rotation settings under the read lock.
func (h *UpstreamProxyHandler) getSettings() *models.RotationSettings {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.settings
}

// setSettings atomically swaps the rotation settings (AUD-9).
func (h *UpstreamProxyHandler) setSettings(settings *models.RotationSettings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.settings = settings
}

// getSelector returns the current proxy selector under the read lock.
func (h *UpstreamProxyHandler) getSelector() ProxySelector {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.selector
}

// setSelector atomically swaps the proxy selector (AUD-9).
func (h *UpstreamProxyHandler) setSelector(selector ProxySelector) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.selector = selector
}

// NewUpstreamProxyHandler creates a new upstream proxy handler
func NewUpstreamProxyHandler(
	selector ProxySelector,
	tracker *UsageTracker,
	settings *models.RotationSettings,
	log *logger.Logger,
) *UpstreamProxyHandler {
	return &UpstreamProxyHandler{
		selector:        selector,
		tracker:         tracker,
		settings:        settings,
		logger:          log,
		removeUnhealthy: settings.RemoveUnhealthy,
	}
}

// HandleHTTPRequest handles HTTP requests (non-CONNECT) with upstream proxy rotation.
// It writes the proxied response directly to w.
func (h *UpstreamProxyHandler) HandleHTTPRequest(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	requestID := uuid.New().String()

	h.logger.Debug("handling proxy request",
		"source", "proxy",
		"request_id", requestID,
		"method", r.Method,
		"url", r.URL.String(),
	)

	// Remove hop-by-hop headers
	h.removeHopByHopHeaders(r)

	// --- Pool-aware path: if a PoolChain was attached by UserAuthMiddleware, use it ---
	reqCtx := r.Context()
	if chain, ok := reqCtx.Value(UserChainContextKey).(*PoolChain); ok && chain != nil {
		resp, proxyID, took, err := chain.SendWithRetry(r, reqCtx, h.getSettings(), h.tracker, h.logger)
		if proxyID > 0 {
			h.recordAsync(proxyID, "", r.URL.String(), r.Method, resp, err, int(took.Milliseconds()), startTime)
		}
		if err != nil {
			h.logger.Error("pool-chain request failed", "request_id", requestID, "error", err)
			proxyError(w, err.Error(), http.StatusBadGateway)
			return
		}
		copyResponse(w, resp)
		return
	}

	// --- Legacy path: global proxy pool ---
	resp, proxyID, took, err := h.sendWithRetry(r, r.Context())
	duration := int(time.Since(startTime).Milliseconds())

	if proxyID > 0 {
		h.recordAsync(proxyID, "", r.URL.String(), r.Method, resp, err, int(took.Milliseconds()), startTime)
	}

	if err != nil {
		h.logger.Error("proxy request failed",
			"source", "proxy",
			"request_id", requestID,
			"error", err,
			"duration_ms", duration,
		)
		proxyError(w, err.Error(), http.StatusBadGateway)
		return
	}

	h.logger.Debug("proxy request completed",
		"source", "proxy",
		"request_id", requestID,
		"status", resp.StatusCode,
		"duration_ms", duration,
	)

	copyResponse(w, resp)
}

// HandleConnectRequest handles HTTPS CONNECT requests.
// It hijacks the client connection, establishes an upstream tunnel,
// and copies data bidirectionally using splice(2) on Linux.
func (h *UpstreamProxyHandler) HandleConnectRequest(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	host := r.Host

	h.logger.Debug("handling CONNECT request",
		"source", "proxy",
		"host", host,
	)

	// Establish upstream connection (pool-chain or global)
	var upstreamConn net.Conn
	var proxyID int
	var took time.Duration
	var err error
	var pooled, targeted bool

	reqCtx := r.Context()
	if chain, ok := reqCtx.Value(UserChainContextKey).(*PoolChain); ok && chain != nil {
		var pk pick
		pooled = true
		upstreamConn, pk, took, err = chain.ConnectWithRetry(host, reqCtx, h.getSettings(), h.tracker, h.logger)
		if err == nil {
			proxyID, targeted = pk.proxy.ID, pk.targeted
		}
	} else {
		upstreamConn, proxyID, took, err = h.connectThroughProxy(host, reqCtx)
	}

	if err != nil {
		h.logger.Error("CONNECT upstream failed",
			"source", "proxy",
			"host", host,
			"error", err,
		)
		proxyError(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer upstreamConn.Close()

	// Hijack the client connection from the HTTP server.
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		h.logger.Error("ResponseWriter does not support Hijack")
		proxyError(w, "hijack not supported", http.StatusInternalServerError)
		return
	}

	clientConn, clientBuf, err := hijacker.Hijack()
	if err != nil {
		h.logger.Error("hijack failed", "error", err)
		return
	}
	defer clientConn.Close()

	// Send 200 Connection Established to the client.
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		h.logger.Error("failed to write CONNECT response", "error", err)
		return
	}

	// Drain any buffered data the HTTP server read ahead.
	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		buffered := make([]byte, clientBuf.Reader.Buffered())
		if _, err := io.ReadFull(clientBuf.Reader, buffered); err == nil {
			upstreamConn.Write(buffered) //nolint:errcheck
		}
	}

	// Bidirectional copy — uses splice(2) on Linux for zero-copy. This blocks
	// until either direction closes or errors.
	fromUpstream, copyErr := BidirectionalCopyCount(clientConn, upstreamConn)
	// Only the upstream side's failures count against the proxy, and a reset
	// after the upstream sent data is how some gateways (DataImpulse, for one)
	// close a tunnel. See TunnelSucceeded.
	tunnelOK := TunnelSucceeded(fromUpstream, copyErr)

	// Record the CONNECT outcome based on the copy result: a tunnel that fails
	// immediately must not be logged as a success (AUD-37). A healthy tunnel
	// eventually returns nil (EOF) and is recorded as success.
	if proxyID > 0 {
		record := RequestRecord{
			ProxyID:      proxyID,
			RequestedURL: "CONNECT://" + host,
			Method:       "CONNECT",
			Success:      tunnelOK,
			ResponseTime: int(took.Milliseconds()), // time to establish, not the tunnel's life
			StatusCode:   200,
			Timestamp:    startTime,
		}
		if !tunnelOK {
			record.ErrorMessage = copyErr.Error()
			// The same rules as for a failed dial (see pick.recordFailure).
			record.KeepStatus = pooled || tunnelUnanswered(copyErr)
			record.LogOnly = targeted
		}
		h.tracker.RecordRequest(context.Background(), record) //nolint:errcheck
	}
}

// hopHeaders are hop-by-hop headers that must not be forwarded in either
// direction (RFC 7230 §6.1). Keys are in canonical
// http.Header form to match http.Header's canonicalization.
var hopHeaders = map[string]struct{}{
	"Connection":          {},
	"Proxy-Connection":    {},
	"Keep-Alive":          {},
	"Proxy-Authenticate":  {},
	"Proxy-Authorization": {},
	"Te":                  {}, // canonical form of "TE"
	"Trailer":             {},
	"Transfer-Encoding":   {},
	"Upgrade":             {},
}

// proxyError answers with an error the proxy port made itself, marked with
// Proxy-Status (RFC 9209) so clients can tell it from a site's own error.
func proxyError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Proxy-Status", "rota")
	http.Error(w, msg, code)
}

// flushWriter sends every chunk on at once.
type flushWriter struct{ http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.ResponseWriter.Write(p)
	if err == nil {
		http.NewResponseController(f.ResponseWriter).Flush() //nolint:errcheck
	}
	return n, err
}

// copyResponse writes an *http.Response to an http.ResponseWriter. A body that
// breaks off aborts the client's connection (http.ErrAbortHandler): returning
// would end a chunked reply normally, and the client would take half a page for
// a whole one.
func copyResponse(w http.ResponseWriter, resp *http.Response) {
	if resp == nil {
		proxyError(w, "empty upstream response", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// Copy headers, stripping hop-by-hop headers so they don't leak from the
	// upstream to the client (AUD-39).
	for k, vv := range resp.Header {
		if _, hop := hopHeaders[k]; hop {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}

	w.WriteHeader(resp.StatusCode)

	// Use pooled buffer for the body copy
	buf := bufPool.Get().([]byte)
	defer bufPool.Put(buf)
	var dst io.Writer = w
	if resp.ContentLength == -1 { // may be a live stream, e.g. server-sent events
		dst = flushWriter{w}
	}
	if _, err := io.CopyBuffer(dst, resp.Body, buf); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// sendWithRetry attempts to send the request with retry and fallback logic
func (h *UpstreamProxyHandler) sendWithRetry(req *http.Request, ctx context.Context) (*http.Response, int, time.Duration, error) {
	settings := h.getSettings()
	selector := h.getSelector()

	maxFallbackRetries := max(settings.FallbackMaxRetries, 1) // 0 would try no proxy at all
	if !settings.Fallback {
		maxFallbackRetries = 1
	}

	perProxyRetries := settings.Retries
	if perProxyRetries <= 0 {
		perProxyRetries = 1
	}

	h.logger.Debug("starting proxy selection",
		"source", "proxy",
		"max_fallback_retries", maxFallbackRetries,
		"per_proxy_retries", perProxyRetries,
	)

	var lastErr error
	triedProxies := make(map[int]bool)
	canRetry := guardBody(req)

	for fallbackAttempt := 0; fallbackAttempt < maxFallbackRetries; fallbackAttempt++ {
		if lastErr != nil && !canRetry() {
			break
		}
		selectedProxy, err := selector.Select(ctx, triedProxies)
		if err != nil {
			if lastErr != nil {
				break // every proxy was tried
			}
			return nil, 0, 0, fmt.Errorf("no proxy available: %w", err)
		}
		triedProxies[selectedProxy.ID] = true

		h.logger.Debug("attempting request with proxy",
			"source", "proxy",
			"proxy_id", selectedProxy.ID,
			"proxy_address", selectedProxy.Address,
			"fallback_attempt", fallbackAttempt+1,
		)

		start := time.Now()
		resp, err := h.tryProxyWithRetries(req, ctx, selectedProxy, perProxyRetries, canRetry)
		took := time.Since(start)
		if err != nil {
			lastErr = fmt.Errorf("proxy %s failed after %d retries: %w", selectedProxy.Address, perProxyRetries, err)
			if ctx.Err() != nil {
				return nil, 0, 0, lastErr // the client went away; not the proxy's failure
			}
			h.logger.Warn("proxy failed after all retries",
				"source", "proxy",
				"proxy_id", selectedProxy.ID,
				"error", err,
			)

			// The stats update applies the 3-consecutive-failures threshold;
			// never mark the proxy failed directly on one failure.
			h.tracker.RecordRequest(context.Background(), RequestRecord{ //nolint:errcheck
				ProxyID:      selectedProxy.ID,
				ProxyAddress: selectedProxy.Address,
				RequestedURL: req.URL.String(),
				Method:       req.Method,
				ErrorMessage: err.Error(),
				Timestamp:    time.Now(),
			})

			continue
		}

		return resp, selectedProxy.ID, took, nil
	}

	return nil, 0, 0, fmt.Errorf("all proxies failed, last error: %w", lastErr)
}

// tryProxyWithRetries attempts to send request through a specific proxy with retries
func (h *UpstreamProxyHandler) tryProxyWithRetries(req *http.Request, ctx context.Context, selectedProxy *models.Proxy, maxRetries int, canRetry func() bool) (*http.Response, error) {
	var lastErr error
	settings := h.getSettings()

	for retry := 0; retry < maxRetries; retry++ {
		transport, err := GetOrCreateTransport(selectedProxy)
		if err != nil {
			lastErr = fmt.Errorf("failed to create transport: %w", err)
			continue
		}

		client := &http.Client{
			Transport: transport,
			Timeout:   time.Duration(settings.Timeout) * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if !settings.FollowRedirect {
					return http.ErrUseLastResponse
				}
				if len(via) >= 10 {
					return fmt.Errorf("stopped after 10 redirects")
				}
				return nil
			},
		}

		clonedReq := req.Clone(ctx)
		clonedReq.RequestURI = ""

		resp, err := client.Do(clonedReq)
		if err != nil {
			// On a redirect-limit (or similar) error, client.Do can return a
			// non-nil response whose body must still be closed (AUD-28).
			if resp != nil {
				resp.Body.Close() //nolint:errcheck
			}
			lastErr = fmt.Errorf("proxy %s failed: %w", selectedProxy.Address, err)
			if !canRetry() {
				return nil, lastErr
			}
		} else {
			return resp, nil
		}
	}

	return nil, lastErr
}

// replayableBody shields a request body from the transport's Close, so an
// attempt that failed before sending any of it can be retried with all of it.
type replayableBody struct {
	r    io.Reader
	read atomic.Bool
}

func (b *replayableBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.read.Store(true)
	}
	return n, err
}

func (b *replayableBody) Close() error { return nil }

// guardBody wraps req.Body and returns a check for whether a retry may resend
// it: once any byte went upstream, a retry would send a truncated body.
func guardBody(req *http.Request) func() bool {
	if req.Body == nil || req.Body == http.NoBody {
		return func() bool { return true }
	}
	b := &replayableBody{r: req.Body}
	req.Body = b
	return func() bool { return !b.read.Load() }
}

// connectThroughProxy establishes a connection through upstream proxy with retry logic
func (h *UpstreamProxyHandler) connectThroughProxy(host string, ctx context.Context) (net.Conn, int, time.Duration, error) {
	settings := h.getSettings()
	selector := h.getSelector()

	maxFallbackRetries := max(settings.FallbackMaxRetries, 1) // 0 would try no proxy at all
	if !settings.Fallback {
		maxFallbackRetries = 1
	}

	perProxyRetries := settings.Retries
	if perProxyRetries <= 0 {
		perProxyRetries = 1
	}

	var lastErr error
	triedProxies := make(map[int]bool)

	for fallbackAttempt := 0; fallbackAttempt < maxFallbackRetries; fallbackAttempt++ {
		selectedProxy, err := selector.Select(ctx, triedProxies)
		if err != nil {
			if lastErr != nil {
				break // every proxy was tried
			}
			return nil, 0, 0, fmt.Errorf("no proxy available: %w", err)
		}
		triedProxies[selectedProxy.ID] = true

		start := time.Now()
		conn, err := h.tryConnectWithRetries(selectedProxy, host, perProxyRetries)
		took := time.Since(start)

		if err != nil {
			lastErr = fmt.Errorf("proxy %s failed after %d retries: %w", selectedProxy.Address, perProxyRetries, err)

			h.tracker.RecordRequest(context.Background(), RequestRecord{ //nolint:errcheck
				ProxyID:      selectedProxy.ID,
				ProxyAddress: selectedProxy.Address,
				RequestedURL: "CONNECT://" + host,
				Method:       "CONNECT",
				ResponseTime: int(took.Milliseconds()),
				ErrorMessage: err.Error(),
				Timestamp:    start,
			})

			continue
		}

		return conn, selectedProxy.ID, took, nil
	}

	return nil, 0, 0, fmt.Errorf("all proxies failed for CONNECT, last error: %w", lastErr)
}

// tryConnectWithRetries attempts to connect through a specific proxy with retries
func (h *UpstreamProxyHandler) tryConnectWithRetries(selectedProxy *models.Proxy, host string, maxRetries int) (net.Conn, error) {
	var lastErr error

	for retry := 0; retry < maxRetries; retry++ {
		conn, err := connectViaProxyStandalone(selectedProxy, host, h.getSettings())
		if err != nil {
			lastErr = fmt.Errorf("proxy %s failed: %w", selectedProxy.Address, err)
			if retry < maxRetries-1 {
				continue
			}
		} else {
			return conn, nil
		}
	}

	return nil, lastErr
}

// removeHopByHopHeaders removes hop-by-hop headers that shouldn't be proxied
func (h *UpstreamProxyHandler) removeHopByHopHeaders(req *http.Request) {
	// Headers named in Connection are hop-by-hop too; read it before deleting it.
	for _, line := range req.Header.Values("Connection") {
		for _, name := range strings.Split(line, ",") {
			if name = strings.TrimSpace(name); name != "" {
				req.Header.Del(name)
			}
		}
	}
	for header := range hopHeaders {
		req.Header.Del(header)
	}
	// net/http would add its own "Go-http-client" to a request without one.
	if _, ok := req.Header["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "")
	}
}

// recordAsync queues a proxy request record; the tracker's batch writer makes
// this a non-blocking channel send.
func (h *UpstreamProxyHandler) recordAsync(proxyID int, proxyAddr, url, method string, resp *http.Response, reqErr error, duration int, ts time.Time) {
	record := RequestRecord{
		ProxyID:      proxyID,
		ProxyAddress: proxyAddr,
		RequestedURL: url,
		Method:       method,
		Success:      reqErr == nil && resp != nil,
		Timestamp:    ts,
	}
	// Only record response time for successful requests so failures don't
	// pollute avg_response_time / MaxResponseTime toward 0 (AUD-38).
	if record.Success {
		record.ResponseTime = duration
	}
	if resp != nil {
		record.StatusCode = resp.StatusCode
	}
	if reqErr != nil {
		record.ErrorMessage = reqErr.Error()
	}
	h.tracker.RecordRequest(context.Background(), record) //nolint:errcheck
}
