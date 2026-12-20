package proxy

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// quarantineRow is the subset of proxy state the quarantine tests assert on.
type quarantineRow struct {
	Status              string
	FailedRequests      int64
	QuarantineSuccesses int
	QuarantineFailures  int
	QuarantinedAt       *time.Time
}

func readQuarantineRow(t *testing.T, pool *pgxpool.Pool, id int) quarantineRow {
	t.Helper()
	var row quarantineRow
	err := pool.QueryRow(context.Background(),
		`SELECT status, failed_requests, quarantine_successes, quarantine_failures, quarantined_at FROM proxies WHERE id = $1`, id,
	).Scan(&row.Status, &row.FailedRequests, &row.QuarantineSuccesses, &row.QuarantineFailures, &row.QuarantinedAt)
	if err != nil {
		t.Fatalf("read quarantine row: %v", err)
	}
	return row
}

func quarantineTestPolicy(recover, escalate int) QuarantinePolicy {
	return QuarantinePolicy{Enabled: true, RecoverSuccesses: recover, EscalateFailures: escalate}
}

// TestRecordHealthCheckQuarantineRecovery verifies the recovery hysteresis: a
// quarantined proxy needs RecoverSuccesses consecutive successful checks to
// return to 'active'; a failure in between resets the success counter.
func TestRecordHealthCheckQuarantineRecovery(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	id := insertTestProxy(t, db.Pool, "10.0.1.1:8080", "quarantined")
	if _, err := db.Pool.Exec(ctx,
		`UPDATE proxies SET quarantined_at = NOW(), failed_requests = 1 WHERE id = $1`, id); err != nil {
		t.Fatalf("seed quarantine state: %v", err)
	}

	check := func(success bool) {
		t.Helper()
		if err := db.Tracker.RecordHealthCheck(ctx, id, success, 10, "boom", quarantineTestPolicy(2, 5)); err != nil {
			t.Fatalf("RecordHealthCheck: %v", err)
		}
	}

	// 1st success: counter increments, still quarantined.
	check(true)
	row := readQuarantineRow(t, db.Pool, id)
	if row.Status != "quarantined" || row.QuarantineSuccesses != 1 {
		t.Fatalf("after 1 success: status = %q, successes = %d; want quarantined/1", row.Status, row.QuarantineSuccesses)
	}

	// Failure: success counter resets.
	check(false)
	row = readQuarantineRow(t, db.Pool, id)
	if row.Status != "quarantined" || row.QuarantineSuccesses != 0 || row.FailedRequests != 1 {
		t.Fatalf("after failure: status = %q, successes = %d, failed = %d; want quarantined/0/1",
			row.Status, row.QuarantineSuccesses, row.FailedRequests)
	}

	// Two consecutive successes: back to active, counters cleared.
	check(true)
	check(true)
	row = readQuarantineRow(t, db.Pool, id)
	if row.Status != "active" || row.QuarantineSuccesses != 0 || row.QuarantineFailures != 0 || row.QuarantinedAt != nil || row.FailedRequests != 0 {
		t.Fatalf("after 2 consecutive successes: %+v; want active with cleared quarantine state", row)
	}
}

// TestRecordHealthCheckQuarantineEscalation verifies that EscalateFailures
// consecutive failed re-checks move a quarantined proxy to 'failed'.
func TestRecordHealthCheckQuarantineEscalation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	id := insertTestProxy(t, db.Pool, "10.0.1.2:8080", "quarantined")

	check := func() {
		t.Helper()
		if err := db.Tracker.RecordHealthCheck(ctx, id, false, 10, "boom", quarantineTestPolicy(2, 3)); err != nil {
			t.Fatalf("RecordHealthCheck: %v", err)
		}
	}

	check()
	check()
	row := readQuarantineRow(t, db.Pool, id)
	if row.Status != "quarantined" || row.QuarantineFailures != 2 {
		t.Fatalf("after 2 failures: status = %q, quarantine_failures = %d; want quarantined/2", row.Status, row.QuarantineFailures)
	}

	check()
	row = readQuarantineRow(t, db.Pool, id)
	if row.Status != "failed" {
		t.Fatalf("after 3 failures: status = %q, want failed", row.Status)
	}
}

// TestRecordHealthCheckNonQuarantinedLegacyWithPolicyEnabled guards the branch
// separation: for a non-quarantined proxy the health-check path keeps the
// legacy 3-consecutive-failure -> 'failed' rule even when the circuit breaker
// is enabled (quarantine entry happens only from live traffic).
func TestRecordHealthCheckNonQuarantinedLegacyWithPolicyEnabled(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	id := insertTestProxy(t, db.Pool, "10.0.1.3:8080", "active")

	for i := 0; i < 3; i++ {
		if err := db.Tracker.RecordHealthCheck(ctx, id, false, 10, "boom", quarantineTestPolicy(2, 5)); err != nil {
			t.Fatalf("RecordHealthCheck: %v", err)
		}
	}
	row := readQuarantineRow(t, db.Pool, id)
	if row.Status != "failed" {
		t.Fatalf("after 3 health-check failures: status = %q, want failed (not quarantined)", row.Status)
	}
	if row.QuarantinedAt != nil {
		t.Fatal("non-quarantine transition must not set quarantined_at")
	}
}

// TestFlushBatchQuarantineEntry verifies the live-traffic batch path: three
// consecutive classified failures flip an active proxy to 'quarantined' (with
// tracking columns set), while a disabled circuit breaker keeps the legacy
// 'failed' target and leaves the tracking columns alone.
func TestFlushBatchQuarantineEntry(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	failRec := func(id int) RequestRecord {
		return RequestRecord{
			ProxyID:      id,
			ProxyAddress: "10.0.1.4:8080",
			Method:       "GET",
			RequestedURL: "http://example.com",
			StatusCode:   502,
			ErrorMessage: "proxy returned 502",
			Timestamp:    time.Now(),
		}
	}

	// Enabled: target 'quarantined'.
	id := insertTestProxy(t, db.Pool, "10.0.1.4:8080", "active")
	db.Tracker.SetFailPolicy("quarantined", 3)
	db.Tracker.flush(ctx, []RequestRecord{failRec(id), failRec(id), failRec(id)})
	row := readQuarantineRow(t, db.Pool, id)
	if row.Status != "quarantined" || row.FailedRequests != 3 || row.QuarantinedAt == nil || row.QuarantineSuccesses != 0 {
		t.Fatalf("enabled: %+v; want quarantined with quarantined_at set", row)
	}

	// Disabled: legacy target 'failed', tracking columns untouched.
	id2 := insertTestProxy(t, db.Pool, "10.0.1.5:8080", "active")
	db.Tracker.SetFailPolicy("failed", 3)
	db.Tracker.flush(ctx, []RequestRecord{failRec(id2), failRec(id2), failRec(id2)})
	row = readQuarantineRow(t, db.Pool, id2)
	if row.Status != "failed" || row.QuarantinedAt != nil {
		t.Fatalf("disabled: %+v; want failed without quarantined_at", row)
	}
}

// TestRecordManualTestResultResolvesQuarantine verifies a manual test applied
// to a quarantined proxy resolves it immediately and resets the counters.
func TestRecordManualTestResultResolvesQuarantine(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	id := insertTestProxy(t, db.Pool, "10.0.1.6:8080", "quarantined")
	if _, err := db.Pool.Exec(ctx,
		`UPDATE proxies SET quarantined_at = NOW(), quarantine_successes = 2, failed_requests = 1 WHERE id = $1`, id); err != nil {
		t.Fatalf("seed quarantine state: %v", err)
	}

	if err := db.Tracker.RecordManualTestResult(ctx, id, true, ""); err != nil {
		t.Fatalf("RecordManualTestResult(success): %v", err)
	}
	row := readQuarantineRow(t, db.Pool, id)
	if row.Status != "active" || row.QuarantineSuccesses != 0 || row.QuarantinedAt != nil {
		t.Fatalf("manual success: %+v; want active with reset quarantine state", row)
	}

	// Re-quarantine, then a manual failure escalates straight to 'failed'.
	if _, err := db.Pool.Exec(ctx,
		`UPDATE proxies SET status = 'quarantined', quarantined_at = NOW(), quarantine_successes = 1 WHERE id = $1`, id); err != nil {
		t.Fatalf("re-quarantine: %v", err)
	}
	if err := db.Tracker.RecordManualTestResult(ctx, id, false, "still broken"); err != nil {
		t.Fatalf("RecordManualTestResult(failure): %v", err)
	}
	row = readQuarantineRow(t, db.Pool, id)
	if row.Status != "failed" || row.QuarantineSuccesses != 0 || row.QuarantinedAt != nil {
		t.Fatalf("manual failure: %+v; want failed with reset quarantine state", row)
	}
}
