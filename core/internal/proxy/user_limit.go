package proxy

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// userLimiter enforces a proxy user's requests_per_minute: at most N requests
// in any 60 s window, keyed by the base username so targets share one budget.
type userLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func newUserLimiter() *userLimiter { return &userLimiter{hits: make(map[string][]time.Time)} }

// allow records a request at now when the user has budget left. perMinute <= 0
// means no limit. When denied, retryAfter is when the oldest hit leaves the window.
func (l *userLimiter) allow(username string, perMinute int, now time.Time) (bool, time.Duration) {
	if perMinute <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-time.Minute)
	h := l.hits[username]
	i := 0
	for i < len(h) && !h[i].After(cutoff) {
		i++
	}
	h = h[i:]
	if len(h) >= perMinute {
		l.hits[username] = h
		return false, h[0].Add(time.Minute).Sub(now)
	}
	l.hits[username] = append(h, now)
	return true, 0
}

// tooManyForUser is the proxy port's 429 for an exhausted requests_per_minute.
func tooManyForUser(perMinute int, retry time.Duration) *http.Response {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(fmt.Sprintf("requests_per_minute limit reached (%d per minute)\n", perMinute))),
	}
	resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp.Header.Set("Retry-After", fmt.Sprint(int(math.Ceil(retry.Seconds()))))
	return resp
}
