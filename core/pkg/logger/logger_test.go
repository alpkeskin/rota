package logger

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// TestHooksSkipDisabledLevels: hooks persist lines (the DB log hook), so a
// line the configured level filters out must not reach them either.
func TestHooksSkipDisabledLevels(t *testing.T) {
	l := New("info")
	var mu sync.Mutex
	var got []string
	l.AddHook(func(_, message string, _ map[string]any) {
		mu.Lock()
		got = append(got, message)
		mu.Unlock()
	})
	l.Debug("debug line", "source", "proxy")
	l.Info("info line", "source", "proxy")
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, []string{"info line"}) {
		t.Fatalf("hooks saw %v, want only the info line", got)
	}
}
