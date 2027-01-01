package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
)

// PoolSelector selects a proxy from a specific pool using the pool's rotation strategy.
// It keeps in-memory state (round-robin index, stick counters) per pool instance.
type PoolSelector struct {
	db     *database.DB
	poolID int
	method string // roundrobin | random | stick
	stick  int    // stick_count
	// defaultTarget is the pool's default residential target (nil = none).
	defaultTarget *models.PoolTarget
	protocols     []string // protocol filter; empty = no restriction

	mu          sync.Mutex
	proxies     []*models.Proxy
	rrIdx       int
	stickIdx    int
	stickServed int
	// targeting maps proxy id to its source's targeting rules; a proxy
	// missing from the map can't be targeted.
	targeting map[int]*providers.Targeting
	tIdx      int // round-robin position among targeted candidates

	loadMu   sync.Mutex // held while ensureFresh loads, so others wait for the list
	loadedAt time.Time  // last successful Refresh, guarded by mu
}

// selectorMaxAge is how old a pool's proxy list may be when a user's chain is
// built on it; the refresh loop runs at the same interval.
const selectorMaxAge = 30 * time.Second

// ensureFresh loads the pool unless it was loaded recently. Only pools with a
// signed-in user are refreshed in the background, so the list can be hours old.
func (ps *PoolSelector) ensureFresh(ctx context.Context) error {
	ps.loadMu.Lock()
	defer ps.loadMu.Unlock()
	ps.mu.Lock()
	fresh := time.Since(ps.loadedAt) < selectorMaxAge
	ps.mu.Unlock()
	if fresh {
		return nil
	}
	return ps.Refresh(ctx)
}

// NewPoolSelector creates a PoolSelector for the given pool.
func NewPoolSelector(db *database.DB, pool models.ProxyPool) *PoolSelector {
	return &PoolSelector{
		db:            db,
		poolID:        pool.ID,
		method:        pool.RotationMethod,
		stick:         pool.StickCount,
		defaultTarget: pool.DefaultTarget,
		protocols:     pool.ProtocolFilters,
	}
}

// sameSettings reports whether the selector was built from pool's current
// rotation settings, default target, and protocol filter.
func (ps *PoolSelector) sameSettings(pool models.ProxyPool) bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.method == pool.RotationMethod && ps.stick == pool.StickCount &&
		reflect.DeepEqual(ps.defaultTarget, pool.DefaultTarget) &&
		slices.Equal(ps.protocols, pool.ProtocolFilters)
}

// Refresh reloads only active/idle proxies that belong to this pool. A
// non-empty protocol filter restricts the candidate list to those protocols,
// keeping the selector consistent with SyncPoolByFilters even between syncs.
func (ps *PoolSelector) Refresh(ctx context.Context) error {
	query := `
		SELECT p.id, p.address, p.protocol, p.username, p.password,
		       p.status, p.requests, p.successful_requests, p.failed_requests,
		       p.avg_response_time, p.last_check, p.last_error, p.created_at, p.updated_at,
		       s.id, s.provider, s.provider_config
		FROM proxies p
		JOIN pool_proxies pp ON pp.proxy_id = p.id
		LEFT JOIN proxy_sources s ON s.id = p.source_id
		WHERE pp.pool_id = $1
		  AND p.status IN ('active', 'idle')
	`
	args := []interface{}{ps.poolID}
	if len(ps.protocols) > 0 {
		query += "	  AND p.protocol = ANY($2)\n"
		args = append(args, ps.protocols)
	}
	query += `	ORDER BY p.id`

	rows, err := ps.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("pool selector refresh: %w", err)
	}
	defer rows.Close()

	var proxies []*models.Proxy
	targeting := map[int]*providers.Targeting{}
	bySource := map[int]*providers.Targeting{} // one TargetingFor per source
	for rows.Next() {
		var p models.Proxy
		var srcID *int
		var provider *string
		var cfg json.RawMessage
		err := rows.Scan(
			&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Password,
			&p.Status, &p.Requests, &p.SuccessfulRequests, &p.FailedRequests,
			&p.AvgResponseTime, &p.LastCheck, &p.LastError, &p.CreatedAt, &p.UpdatedAt,
			&srcID, &provider, &cfg,
		)
		if err != nil {
			return fmt.Errorf("pool selector scan: %w", err)
		}
		proxies = append(proxies, &p)
		if srcID == nil || provider == nil {
			continue
		}
		tg, seen := bySource[*srcID]
		if !seen {
			tg, err = providers.TargetingFor(*provider, cfg)
			if err != nil {
				tg = nil // a broken config makes the source untargetable, not the pool
			}
			bySource[*srcID] = tg
		}
		if tg != nil && (tg.Targetable == nil || tg.Targetable(upstreamOf(&p))) {
			targeting[p.ID] = tg
		}
	}

	if err := rows.Err(); err != nil {
		// keep the previous list rather than serve part of the pool
		return fmt.Errorf("pool selector refresh: %w", err)
	}

	ps.mu.Lock()
	ps.proxies = proxies
	ps.targeting = targeting
	ps.loadedAt = time.Now()
	// fix out-of-bounds indices after refresh
	if ps.rrIdx >= len(proxies) {
		ps.rrIdx = 0
	}
	if ps.stickIdx >= len(proxies) {
		ps.stickIdx = 0
		ps.stickServed = 0
	}
	ps.mu.Unlock()
	return nil
}

// HasActive returns true if the pool currently has at least one active/idle proxy.
func (ps *PoolSelector) HasActive() bool {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.proxies) > 0
}

// Select picks the next proxy not in tried according to the pool's rotation
// method.
func (ps *PoolSelector) Select(_ context.Context, tried map[int]bool) (*models.Proxy, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	n := len(ps.proxies)
	if n == 0 {
		return nil, fmt.Errorf("pool %d has no active proxies", ps.poolID)
	}

	start := ps.rrIdx
	switch ps.method {
	case "random":
		// math/rand/v2: per-goroutine, lock-free; crypto randomness isn't needed
		// for pool load balancing (matches RandomSelector).
		start = rand.IntN(n)
	case "stick":
		start = ps.stickIdx
	}
	i := nextUntried(ps.proxies, start, tried)
	if i < 0 {
		return nil, errNoUntried
	}

	switch ps.method {
	case "random":
	case "stick":
		if i != ps.stickIdx {
			break // a retry; one failure must not move everyone off the sticky proxy
		}
		ps.stickServed++
		if ps.stick <= 0 {
			ps.stick = 10
		}
		if ps.stickServed >= ps.stick {
			// advance to next proxy round-robin style
			ps.stickIdx = (ps.stickIdx + 1) % n
			ps.stickServed = 0
		}
	default: // roundrobin
		ps.rrIdx = (i + 1) % n
	}
	return ps.proxies[i], nil
}

// RemoveProxy removes a specific proxy from the in-memory list (called after failure).
func (ps *PoolSelector) RemoveProxy(proxyID int) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	filtered := ps.proxies[:0]
	for _, p := range ps.proxies {
		if p.ID != proxyID {
			filtered = append(filtered, p)
		}
	}
	ps.proxies = filtered

	// fix indices
	n := len(ps.proxies)
	if n == 0 {
		ps.rrIdx = 0
		ps.stickIdx = 0
		ps.stickServed = 0
	} else {
		if ps.rrIdx >= n {
			ps.rrIdx = 0
		}
		if ps.stickIdx >= n {
			ps.stickIdx = 0
			ps.stickServed = 0
		}
	}
}

// TargetError means no proxy in the user's pools can serve the target.
type TargetError struct{ Missing []string }

func (e *TargetError) Error() string {
	if len(e.Missing) > 0 {
		return "no proxy in your pools supports: " + strings.Join(e.Missing, ", ")
	}
	return "no live proxy in your pools supports this target"
}

// upstreamOf returns the proxy's stored address and credentials.
func upstreamOf(p *models.Proxy) providers.Upstream {
	u := providers.Upstream{Address: p.Address}
	if p.Username != nil {
		u.Username = *p.Username
	}
	if p.Password != nil {
		u.Password = *p.Password
	}
	return u
}

// SelectFor picks a proxy that can serve t, rotating round-robin among the
// capable ones (random for random pools). A zero t behaves like Select.
// With no capable proxy it returns the keys no proxy here supports.
func (ps *PoolSelector) SelectFor(ctx context.Context, t providers.Target, tried map[int]bool) (*models.Proxy, *providers.Targeting, []string, error) {
	if t.IsZero() {
		p, err := ps.Select(ctx, tried)
		return p, nil, nil, err
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()

	var candidates []*models.Proxy
	var missing []string
	anyTargetable := false
	for _, p := range ps.proxies {
		tg := ps.targeting[p.ID]
		if tg == nil {
			continue
		}
		m := tg.Supports(t)
		if !anyTargetable {
			missing, anyTargetable = m, true
		} else {
			missing = slices.DeleteFunc(missing, func(k string) bool { return !slices.Contains(m, k) })
		}
		if len(m) == 0 && !tried[p.ID] {
			candidates = append(candidates, p)
		}
	}
	if !anyTargetable {
		missing = t.Keys()
	}
	if len(candidates) == 0 {
		return nil, nil, missing, fmt.Errorf("pool %d has no proxy for this target", ps.poolID)
	}
	var p *models.Proxy
	if ps.method == "random" {
		p = candidates[rand.IntN(len(candidates))]
	} else {
		p = candidates[ps.tIdx%len(candidates)]
		ps.tIdx++
	}
	return p, ps.targeting[p.ID], nil, nil
}
