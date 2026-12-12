package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
)

// TestLogsToSendAdvancesPastFilteredRows: with a level filter on, a page of
// non-matching rows must still move the cursor, or the stream re-reads the
// same page forever.
func TestLogsToSendAdvancesPastFilteredRows(t *testing.T) {
	logs := []models.Log{{ID: 7, Level: "warning"}, {ID: 8, Level: "error"}, {ID: 9, Level: "warning"}}

	send, cursor := logsToSend(logs, []string{"error"}, 6)
	if len(send) != 1 || send[0].ID != 8 || cursor != 9 {
		t.Fatalf("send=%v cursor=%d, want only id 8 and cursor 9", send, cursor)
	}
	send, cursor = logsToSend(logs[:1], []string{"error"}, 6)
	if len(send) != 0 || cursor != 7 {
		t.Fatalf("all filtered: send=%v cursor=%d, want none and cursor 7", send, cursor)
	}
	if _, cursor = logsToSend(nil, nil, 6); cursor != 6 {
		t.Fatalf("empty page moved the cursor to %d", cursor)
	}
}

// TestSharedStatsLoadsOncePerTTL: every dashboard tab polls stats every 5s;
// the heavy query must run once per TTL, not once per tab.
func TestSharedStatsLoadsOncePerTTL(t *testing.T) {
	calls := 0
	c := &sharedStats{ttl: 50 * time.Millisecond, load: func(context.Context) (any, error) {
		calls++
		return calls, nil
	}}
	ctx := context.Background()
	a, _ := c.get(ctx)
	b, _ := c.get(ctx)
	if calls != 1 || a != b {
		t.Fatalf("calls=%d a=%v b=%v, want one load shared", calls, a, b)
	}
	time.Sleep(60 * time.Millisecond)
	if _, _ = c.get(ctx); calls != 2 {
		t.Fatalf("calls=%d after TTL, want 2", calls)
	}
}
