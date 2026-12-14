package proxy

import (
	"container/list"
	"net/http"
	"sync"

	"github.com/alpkeskin/rota/core/internal/models"
)

// idleCloser is what the LRU closes on eviction (*http.Transport).
type idleCloser interface{ CloseIdleConnections() }

// lru is a fixed-size, least-recently-used cache. Evicted values get
// CloseIdleConnections so their pooled connections don't linger.
type lru struct {
	mu    sync.Mutex
	cap   int
	order *list.List // front = most recent; elements hold *lruEntry
	items map[string]*list.Element
}

type lruEntry struct {
	key string
	val idleCloser
}

func newLRU(capacity int) *lru {
	return &lru{cap: capacity, order: list.New(), items: make(map[string]*list.Element)}
}

func (l *lru) get(key string) (idleCloser, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	el, ok := l.items[key]
	if !ok {
		return nil, false
	}
	l.order.MoveToFront(el)
	return el.Value.(*lruEntry).val, true
}

// add stores v unless key is already present, and returns the stored value.
func (l *lru) add(key string, v idleCloser) idleCloser {
	l.mu.Lock()
	if el, ok := l.items[key]; ok {
		l.order.MoveToFront(el)
		l.mu.Unlock()
		return el.Value.(*lruEntry).val
	}
	l.items[key] = l.order.PushFront(&lruEntry{key, v})
	var evicted idleCloser
	if l.order.Len() > l.cap {
		last := l.order.Back()
		l.order.Remove(last)
		e := last.Value.(*lruEntry)
		delete(l.items, e.key)
		evicted = e.val
	}
	l.mu.Unlock()
	if evicted != nil {
		evicted.CloseIdleConnections()
	}
	return v
}

func (l *lru) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.order.Len()
}

// targetedTransports holds transports for rewritten (targeted) upstreams.
// Every session id is a new username, so unlike transportCache this one is
// bounded.
var targetedTransports = newLRU(1000)

// targetedTransport is GetOrCreateTransport for a targeted upstream.
func targetedTransport(p *models.Proxy) (*http.Transport, error) {
	key := transportCacheKey(p)
	if t, ok := targetedTransports.get(key); ok {
		return t.(*http.Transport), nil
	}
	t, err := CreateProxyTransport(p)
	if err != nil {
		return nil, err
	}
	stored := targetedTransports.add(key, t)
	if stored != t {
		t.CloseIdleConnections()
	}
	return stored.(*http.Transport), nil
}
