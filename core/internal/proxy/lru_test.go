package proxy

import (
	"fmt"
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
)

type fakeIdle struct{ closed bool }

func (f *fakeIdle) CloseIdleConnections() { f.closed = true }

func TestLRUEvicts(t *testing.T) {
	l := newLRU(3)
	vals := map[string]*fakeIdle{}
	for _, k := range []string{"a", "b", "c"} {
		vals[k] = &fakeIdle{}
		l.add(k, vals[k])
	}
	if _, ok := l.get("a"); !ok {
		t.Fatal("a missing")
	}
	vals["d"] = &fakeIdle{}
	l.add("d", vals["d"])
	if _, ok := l.get("b"); ok || !vals["b"].closed {
		t.Errorf("least recently used b must be evicted and closed (closed=%v)", vals["b"].closed)
	}
	if _, ok := l.get("a"); !ok || vals["a"].closed {
		t.Error("a was used and must stay")
	}
	if got := l.add("a", &fakeIdle{}); got != vals["a"] {
		t.Error("add must keep the stored value")
	}
	if l.len() != 3 {
		t.Errorf("len %d", l.len())
	}
}

func TestTargetedTransportBounded(t *testing.T) {
	for i := range 1001 {
		user := fmt.Sprintf("u-%d", i)
		if _, err := targetedTransport(&models.Proxy{Address: "127.0.0.1:1", Protocol: "http", Username: &user}); err != nil {
			t.Fatal(err)
		}
	}
	if n := targetedTransports.len(); n != 1000 {
		t.Errorf("cache holds %d transports, want 1000", n)
	}
}
