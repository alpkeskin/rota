package proxy

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/jackc/pgx/v5"
)

const (
	// usageQueueSize bounds the in-flight record buffer; on overflow records are
	// dropped (stats are best-effort) rather than blocking the request path.
	usageQueueSize = 8192
	// usageMaxBatch flushes early once this many records accumulate.
	usageMaxBatch = 500
	// usageFlushInterval is the periodic flush cadence.
	usageFlushInterval = time.Second
)

// UsageTracker tracks proxy usage and updates statistics.
//
// On the request hot path, per-request synchronous DB writes (one INSERT + one
// UPDATE each) are the dominant scaling cost. When a batch writer is started
// (StartBatchWriter), RecordRequest instead enqueues onto a buffered channel and
// a single worker coalesces records: bulk-inserting proxy_requests via CopyFrom
// and folding per-proxy stat deltas into one UPDATE per proxy per flush window.
// This turns O(requests) round-trips into O(distinct proxies / second).
type UsageTracker struct {
	repo *repository.ProxyRepository

	recordCh chan RequestRecord
	stopCh   chan struct{}
	wg       sync.WaitGroup
	started  atomic.Bool
	closed   atomic.Bool
	dropped  atomic.Int64
	logger   *logger.Logger
	// failPolicy is the consecutive-failure threshold policy for the batch stat
	// writer: which status to flip a proxy to ('quarantined' with the circuit
	// breaker enabled, 'failed' legacy) and at how many trailing failures.
	// Hot-swapped by Server.ReloadSettings while flush goroutines read it.
	failPolicy atomic.Value // failPolicyValue
}

type failPolicyValue struct {
	status    string
	threshold int
}

// NewUsageTracker creates a new usage tracker. It writes synchronously until
// StartBatchWriter is called.
func NewUsageTracker(repo *repository.ProxyRepository) *UsageTracker {
	t := &UsageTracker{
		repo: repo,
	}
	t.failPolicy.Store(failPolicyValue{status: "failed", threshold: 3})
	return t
}

// SetFailPolicy hot-swaps the threshold policy used by the batch stat writer.
// A non-positive threshold falls back to the legacy value of 3.
func (t *UsageTracker) SetFailPolicy(status string, threshold int) {
	if threshold < 1 {
		threshold = 3
	}
	if status == "" {
		status = "failed"
	}
	t.failPolicy.Store(failPolicyValue{status: status, threshold: threshold})
}

func (t *UsageTracker) getFailPolicy() failPolicyValue {
	if v, ok := t.failPolicy.Load().(failPolicyValue); ok && v.status != "" {
		return v
	}
	return failPolicyValue{status: "failed", threshold: 3}
}

// StartBatchWriter enables asynchronous batched stat writes. Idempotent.
func (t *UsageTracker) StartBatchWriter(log *logger.Logger) {
	if !t.started.CompareAndSwap(false, true) {
		return
	}
	t.logger = log
	t.recordCh = make(chan RequestRecord, usageQueueSize)
	t.stopCh = make(chan struct{})
	t.wg.Add(1)
	go t.batchWriter()
}

// Stop drains and flushes any buffered records and stops the batch writer.
func (t *UsageTracker) Stop() {
	if !t.started.Load() || !t.closed.CompareAndSwap(false, true) {
		return
	}
	close(t.stopCh)
	t.wg.Wait()
	if d := t.dropped.Load(); d > 0 && t.logger != nil {
		t.logger.Warn("usage tracker dropped records under load", "dropped", d)
	}
}

// RequestRecord represents a single proxy request
type RequestRecord struct {
	ProxyID      int
	ProxyAddress string
	RequestedURL string
	Method       string
	Success      bool
	ResponseTime int // milliseconds
	StatusCode   int
	ErrorMessage string
	Timestamp    time.Time
}

// RecordRequest records a proxy request. With the batch writer running it is a
// non-blocking enqueue (dropping on overflow); otherwise it writes synchronously.
func (t *UsageTracker) RecordRequest(ctx context.Context, record RequestRecord) error {
	if t.started.Load() && !t.closed.Load() {
		select {
		case t.recordCh <- record:
		default:
			t.dropped.Add(1)
		}
		return nil
	}
	// Synchronous fallback (before StartBatchWriter): a one-record flush, so
	// the stats rule lives only in updateStatsBatchSQL.
	t.flush(ctx, []RequestRecord{record})
	return nil
}

// batchWriter consumes records, flushing on size or the flush interval.
func (t *UsageTracker) batchWriter() {
	defer t.wg.Done()

	ticker := time.NewTicker(usageFlushInterval)
	defer ticker.Stop()

	batch := make([]RequestRecord, 0, usageMaxBatch)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		t.flush(ctx, batch)
		cancel()
		batch = batch[:0]
	}

	for {
		select {
		case rec := <-t.recordCh:
			batch = append(batch, rec)
			if len(batch) >= usageMaxBatch {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-t.stopCh:
			// Drain anything still buffered, then final flush.
			for {
				select {
				case rec := <-t.recordCh:
					batch = append(batch, rec)
					if len(batch) >= usageMaxBatch {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

// proxyAgg accumulates a flush window's deltas for one proxy, preserving the
// sequential consecutive-failure semantics of a per-request update.
type proxyAgg struct {
	reqDelta       int
	succDelta      int
	sumRT          int64 // sum of successful response times (ms)
	trailingFails  int   // consecutive failures at the tail of the window
	hadSuccess     bool  // any success in the window (resets prior fail count)
	lastWasSuccess bool
	lastError      string
	lastTS         time.Time
}

// aggregateRecords folds a flush window into per-proxy deltas, preserving the
// arrival order of first appearance and the sequential consecutive-failure
// semantics. Pure/deterministic so it can be unit-tested without a DB.
func aggregateRecords(batch []RequestRecord) (order []int, aggs map[int]*proxyAgg) {
	aggs = make(map[int]*proxyAgg, len(batch))
	order = make([]int, 0, len(batch))
	for i := range batch {
		r := &batch[i]
		a, ok := aggs[r.ProxyID]
		if !ok {
			a = &proxyAgg{}
			aggs[r.ProxyID] = a
			order = append(order, r.ProxyID)
		}
		a.reqDelta++
		if r.Success {
			a.succDelta++
			a.sumRT += int64(r.ResponseTime)
			a.trailingFails = 0
			a.hadSuccess = true
			a.lastWasSuccess = true
			a.lastError = ""
		} else {
			a.trailingFails++
			a.lastWasSuccess = false
			a.lastError = r.ErrorMessage
		}
		a.lastTS = r.Timestamp
	}
	return order, aggs
}

// updateStatsBatchSQL folds a flush window's per-proxy deltas into a single row
// update. It reproduces the per-request AUD-17/AUD-38 semantics:
//   - avg weighted by successful_requests (batched sum == sequential result),
//   - a success anywhere in the window resets the consecutive-failure count,
//   - only trailing failures accumulate, flipping the proxy to $10 (the
//     quarantine target status) at >= $11 trailing failures.
//
// The quarantine columns are touched only when $10 is 'quarantined', so a
// disabled circuit breaker (target 'failed') leaves them alone.
const updateStatsBatchSQL = `
	UPDATE proxies SET
		requests = requests + $2,
		successful_requests = successful_requests + $3,
		avg_response_time = CASE
			WHEN $3 > 0 THEN ((avg_response_time * successful_requests + $4) / (successful_requests + $3))::INTEGER
			ELSE avg_response_time
		END,
		failed_requests = CASE
			WHEN $5 THEN 0
			WHEN $6 THEN $7
			ELSE failed_requests + $7
		END,
		last_check = $9,
		last_error = CASE WHEN $5 THEN NULL ELSE $8 END,
		quarantine_successes = CASE
			WHEN $10 <> 'quarantined' THEN quarantine_successes
			WHEN $5 THEN 0
			WHEN $6 THEN (CASE WHEN $7 >= $11 THEN 0 ELSE quarantine_successes END)
			ELSE (CASE WHEN failed_requests + $7 >= $11 THEN 0 ELSE quarantine_successes END)
		END,
		quarantine_failures = CASE
			WHEN $10 <> 'quarantined' THEN quarantine_failures
			WHEN $5 THEN 0
			WHEN $6 THEN (CASE WHEN $7 >= $11 THEN 0 ELSE quarantine_failures END)
			ELSE (CASE WHEN failed_requests + $7 >= $11 THEN 0 ELSE quarantine_failures END)
		END,
		quarantined_at = CASE
			WHEN $10 <> 'quarantined' THEN quarantined_at
			WHEN $5 THEN NULL
			WHEN $6 THEN (CASE WHEN $7 >= $11 THEN NOW() ELSE quarantined_at END)
			ELSE (CASE WHEN failed_requests + $7 >= $11 THEN NOW() ELSE quarantined_at END)
		END,
		status = CASE
			WHEN $5 THEN 'active'
			WHEN $6 THEN (CASE WHEN $7 >= $11 THEN $10 ELSE status END)
			ELSE (CASE WHEN failed_requests + $7 >= $11 THEN $10 ELSE status END)
		END,
		updated_at = NOW()
	WHERE id = $1
`

// flush bulk-inserts the request rows and applies coalesced per-proxy stat updates.
func (t *UsageTracker) flush(ctx context.Context, batch []RequestRecord) {
	pool := t.repo.GetDB().Pool

	// 1. Bulk insert request rows via CopyFrom (one round-trip).
	rows := make([][]any, 0, len(batch))
	for _, r := range batch {
		var statusCode *int
		if r.StatusCode > 0 {
			sc := r.StatusCode
			statusCode = &sc
		}
		var errMsg *string
		if r.ErrorMessage != "" {
			e := r.ErrorMessage
			errMsg = &e
		}
		rows = append(rows, []any{
			r.ProxyID, r.ProxyAddress, r.Method, r.RequestedURL,
			statusCode, r.Success, r.ResponseTime, errMsg, r.Timestamp,
		})
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"proxy_requests"},
		[]string{"proxy_id", "proxy_address", "method", "url", "status_code", "success", "response_time", "error", "timestamp"},
		pgx.CopyFromRows(rows)); err != nil {
		t.logErr("failed to bulk-insert proxy requests", err)
	}

	// 2. Aggregate per proxy in arrival order.
	order, aggs := aggregateRecords(batch)

	// 3. One UPDATE per proxy, pipelined in a single batch (one round-trip).
	policy := t.getFailPolicy()
	b := &pgx.Batch{}
	for _, id := range order {
		a := aggs[id]
		var lastErr *string
		if !a.lastWasSuccess && a.lastError != "" {
			lastErr = &a.lastError
		}
		b.Queue(updateStatsBatchSQL, id, a.reqDelta, a.succDelta, a.sumRT,
			a.lastWasSuccess, a.hadSuccess, a.trailingFails, lastErr, a.lastTS,
			policy.status, policy.threshold)
	}
	br := pool.SendBatch(ctx, b)
	for range order {
		if _, err := br.Exec(); err != nil {
			t.logErr("failed to update proxy stats", err)
		}
	}
	br.Close()
}

func (t *UsageTracker) logErr(msg string, err error) {
	if t.logger != nil {
		t.logger.Error(msg, "error", err)
	} else {
		fmt.Fprintf(os.Stderr, "usage tracker: %s: %v\n", msg, err)
	}
}

// RecordHealthCheck records a health check result.
//
// For non-quarantined proxies it keeps the AUD-17 semantics: a failure
// increments failed_requests and flips the proxy to 'failed' at 3; a success
// resets the counter and reactivates.
//
// For a proxy already in 'quarantined' (and qp.Enabled) the circuit-breaker
// hysteresis applies instead: a success increments quarantine_successes and
// only returns the proxy to 'active' after qp.RecoverSuccesses consecutive
// successes; a failure increments failed_requests and escalates to 'failed'
// after qp.EscalateFailures consecutive failures. This keeps pool crons from
// reviving a half-dead proxy on a single lucky check.
func (t *UsageTracker) RecordHealthCheck(ctx context.Context, proxyID int, success bool, responseTime int, errorMsg string, qp QuarantinePolicy) error {
	now := time.Now()

	query := `
		UPDATE proxies
		SET
			last_check = $1,
			last_error = CASE WHEN $2 THEN NULL ELSE $3 END,
			failed_requests = CASE WHEN $2 THEN 0 ELSE failed_requests + 1 END,
		quarantine_successes = CASE
			WHEN NOT $7 OR status <> 'quarantined' THEN quarantine_successes
			WHEN $2 THEN (CASE WHEN (quarantine_successes + 1) >= $5 THEN 0 ELSE quarantine_successes + 1 END)
			ELSE 0
		END,
		quarantine_failures = CASE
			WHEN NOT $7 OR status <> 'quarantined' THEN quarantine_failures
			WHEN $2 THEN 0
			ELSE (CASE WHEN (quarantine_failures + 1) >= $6 THEN 0 ELSE quarantine_failures + 1 END)
		END,
		quarantined_at = CASE
			WHEN $7 AND status = 'quarantined' AND (
				($2 AND (quarantine_successes + 1) >= $5)
				OR (NOT $2 AND (quarantine_failures + 1) >= $6)
			) THEN NULL
			ELSE quarantined_at
		END,
		status = CASE
			WHEN $7 AND status = 'quarantined' THEN (CASE
				WHEN $2 AND (quarantine_successes + 1) >= $5 THEN 'active'
				WHEN NOT $2 AND (quarantine_failures + 1) >= $6 THEN 'failed'
				ELSE 'quarantined'
			END)
			WHEN $2 THEN 'active'
			WHEN (failed_requests + 1) >= 3 THEN 'failed'
			ELSE status
		END,
			updated_at = NOW()
		WHERE id = $4
	`

	var lastError *string
	if errorMsg != "" {
		lastError = &errorMsg
	}

	_, err := t.repo.GetDB().Pool.Exec(ctx, query, now, success, lastError, proxyID,
		qp.RecoverSuccesses, qp.EscalateFailures, qp.Enabled)
	return err
}

// RecordManualTestResult persists the result of an explicit manual proxy test.
// Status is applied immediately: success -> 'active', failure -> 'failed'.
// The consecutive-failure counter is kept consistent: reset on success,
// incremented on failure.
func (t *UsageTracker) RecordManualTestResult(ctx context.Context, proxyID int, success bool, errorMsg string) error {
	now := time.Now()

	var lastError *string
	if !success && errorMsg != "" {
		lastError = &errorMsg
	}

	status := "failed"
	if success {
		status = "active"
	}

	// A manual test always lands on 'active' or 'failed', so it resolves any
	// quarantine immediately (the user's judgment wins over the automatic
	// machine); the quarantine counters are reset with it.
	query := `
		UPDATE proxies
		SET
			last_check = $1,
			last_error = $2,
		status = $3,
		failed_requests = CASE WHEN $4 THEN 0 ELSE failed_requests + 1 END,
		quarantine_successes = 0,
		quarantine_failures = 0,
		quarantined_at = NULL,
			updated_at = NOW()
		WHERE id = $5
	`

	_, err := t.repo.GetDB().Pool.Exec(ctx, query, now, lastError, status, success, proxyID)
	return err
}
