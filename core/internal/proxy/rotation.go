package proxy

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/jackc/pgx/v5"
)

// ProxySelector defines the interface for proxy selection strategies
type ProxySelector interface {
	// Select returns the next proxy whose id is not in tried.
	Select(ctx context.Context, tried map[int]bool) (*models.Proxy, error)
	Refresh(ctx context.Context) error
}

// nextUntried returns the index of the first proxy at or after start, wrapping
// around, that is not in tried; -1 when there is none.
func nextUntried(proxies []*models.Proxy, start int, tried map[int]bool) int {
	for i := range proxies {
		j := (start + i) % len(proxies)
		if !tried[proxies[j].ID] {
			return j
		}
	}
	return -1
}

var errNoUntried = errors.New("no untried proxies left")

// BaseSelector contains common fields for all selectors
type BaseSelector struct {
	repo     *repository.ProxyRepository
	proxies  []*models.Proxy
	settings *models.RotationSettings
	mu       sync.RWMutex
}

// RandomSelector selects a random proxy
type RandomSelector struct {
	*BaseSelector
}

// NewRandomSelector creates a new random selector
func NewRandomSelector(repo *repository.ProxyRepository, settings *models.RotationSettings) *RandomSelector {
	return &RandomSelector{
		BaseSelector: &BaseSelector{
			repo:     repo,
			proxies:  make([]*models.Proxy, 0),
			settings: settings,
		},
	}
}

// Select returns a random proxy from the available pool
func (s *RandomSelector) Select(_ context.Context, tried map[int]bool) (*models.Proxy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.proxies) == 0 {
		return nil, fmt.Errorf("no proxies available")
	}

	// math/rand/v2 is per-goroutine and lock-free — far cheaper than crypto/rand
	// in the selection hot path, and cryptographic randomness isn't needed for
	// load balancing.
	i := nextUntried(s.proxies, rand.IntN(len(s.proxies)), tried)
	if i < 0 {
		return nil, errNoUntried
	}
	return s.proxies[i], nil
}

// Refresh reloads the proxy list from database
func (s *RandomSelector) Refresh(ctx context.Context) error {
	proxies, err := s.loadActiveProxiesWithSettings(ctx, s.settings)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.proxies = proxies
	s.mu.Unlock()

	return nil
}

// RoundRobinSelector selects proxies in sequential order
type RoundRobinSelector struct {
	*BaseSelector
	index int
}

// NewRoundRobinSelector creates a new round-robin selector
func NewRoundRobinSelector(repo *repository.ProxyRepository, settings *models.RotationSettings) *RoundRobinSelector {
	return &RoundRobinSelector{
		BaseSelector: &BaseSelector{
			repo:     repo,
			proxies:  make([]*models.Proxy, 0),
			settings: settings,
		},
		index: 0,
	}
}

// Select returns the next proxy in round-robin fashion
func (s *RoundRobinSelector) Select(_ context.Context, tried map[int]bool) (*models.Proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.proxies) == 0 {
		return nil, fmt.Errorf("no proxies available")
	}

	i := nextUntried(s.proxies, s.index, tried)
	if i < 0 {
		return nil, errNoUntried
	}
	s.index = (i + 1) % len(s.proxies)

	return s.proxies[i], nil
}

// Refresh reloads the proxy list from database
func (s *RoundRobinSelector) Refresh(ctx context.Context) error {
	proxies, err := s.loadActiveProxiesWithSettings(ctx, s.settings)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.proxies = proxies
	// Reset index if it's out of bounds
	if s.index >= len(s.proxies) {
		s.index = 0
	}
	s.mu.Unlock()

	return nil
}

// LeastConnectionsSelector selects the proxy with the lowest usage count
type LeastConnectionsSelector struct {
	*BaseSelector
	// counts holds live in-memory usage per proxy id, incremented at selection.
	// proxy.Requests is only a stale 30s DB snapshot that never changes in memory,
	// so selecting on it always returns the same proxy (AUD-12).
	countsMu sync.Mutex
	counts   map[int]int64
}

// NewLeastConnectionsSelector creates a new least connections selector
func NewLeastConnectionsSelector(repo *repository.ProxyRepository, settings *models.RotationSettings) *LeastConnectionsSelector {
	return &LeastConnectionsSelector{
		BaseSelector: &BaseSelector{
			repo:     repo,
			proxies:  make([]*models.Proxy, 0),
			settings: settings,
		},
		counts: make(map[int]int64),
	}
}

// Select returns the proxy with the lowest live in-memory usage count
func (s *LeastConnectionsSelector) Select(_ context.Context, tried map[int]bool) (*models.Proxy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.proxies) == 0 {
		return nil, fmt.Errorf("no proxies available")
	}

	s.countsMu.Lock()
	defer s.countsMu.Unlock()

	// Pick the proxy with the lowest live count so load actually rotates.
	var minProxy *models.Proxy
	for _, proxy := range s.proxies {
		if !tried[proxy.ID] && (minProxy == nil || s.counts[proxy.ID] < s.counts[minProxy.ID]) {
			minProxy = proxy
		}
	}
	if minProxy == nil {
		return nil, errNoUntried
	}

	s.counts[minProxy.ID]++
	return minProxy, nil
}

// Refresh reloads the proxy list from database
func (s *LeastConnectionsSelector) Refresh(ctx context.Context) error {
	proxies, err := s.loadActiveProxiesWithSettings(ctx, s.settings)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.proxies = proxies
	s.mu.Unlock()

	// Prune counters for proxies that no longer exist so the map can't grow
	// unbounded; keep surviving proxies' counts to preserve fairness.
	s.countsMu.Lock()
	live := make(map[int]int64, len(proxies))
	for _, p := range proxies {
		if c, ok := s.counts[p.ID]; ok {
			live[p.ID] = c
		}
	}
	s.counts = live
	s.countsMu.Unlock()

	return nil
}

// TimeBasedSelector selects proxy based on time intervals
type TimeBasedSelector struct {
	*BaseSelector
	interval time.Duration
}

// NewTimeBasedSelector creates a new time-based selector
func NewTimeBasedSelector(repo *repository.ProxyRepository, settings *models.RotationSettings, intervalSeconds int) *TimeBasedSelector {
	return &TimeBasedSelector{
		BaseSelector: &BaseSelector{
			repo:     repo,
			proxies:  make([]*models.Proxy, 0),
			settings: settings,
		},
		interval: time.Duration(intervalSeconds) * time.Second,
	}
}

// Select returns a proxy based on current time interval
func (s *TimeBasedSelector) Select(_ context.Context, tried map[int]bool) (*models.Proxy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.proxies) == 0 {
		return nil, fmt.Errorf("no proxies available")
	}

	// Calculate index based on time intervals
	now := time.Now().Unix()
	intervalCount := now / int64(s.interval.Seconds())
	// A retry moves past the interval's proxy; the next request starts with it again.
	i := nextUntried(s.proxies, int(intervalCount%int64(len(s.proxies))), tried)
	if i < 0 {
		return nil, errNoUntried
	}
	return s.proxies[i], nil
}

// Refresh reloads the proxy list from database
func (s *TimeBasedSelector) Refresh(ctx context.Context) error {
	proxies, err := s.loadActiveProxiesWithSettings(ctx, s.settings)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.proxies = proxies
	s.mu.Unlock()

	return nil
}

// Helper function to load active proxies from database with settings filters
func (b *BaseSelector) loadActiveProxiesWithSettings(ctx context.Context, settings *models.RotationSettings) ([]*models.Proxy, error) {
	// Get all active and idle proxies (not failed)
	query := `
		SELECT
			id, address, protocol, username, password, status,
			requests, successful_requests, failed_requests,
			avg_response_time, last_check, last_error, created_at, updated_at
		FROM proxies
		WHERE status IN ('active', 'idle')
		ORDER BY address
	`

	rows, err := b.repo.GetDB().Pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to load proxies: %w", err)
	}
	defer rows.Close()

	proxies := make([]*models.Proxy, 0)
	for rows.Next() {
		var p models.Proxy
		err := rows.Scan(
			&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Password, &p.Status,
			&p.Requests, &p.SuccessfulRequests, &p.FailedRequests,
			&p.AvgResponseTime, &p.LastCheck, &p.LastError, &p.CreatedAt, &p.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan proxy: %w", err)
		}

		// Apply filters if settings provided
		if settings != nil {
			// Protocol filter
			if len(settings.AllowedProtocols) > 0 {
				allowed := false
				for _, protocol := range settings.AllowedProtocols {
					if p.Protocol == protocol {
						allowed = true
						break
					}
				}
				if !allowed {
					continue
				}
			}

			// Max response time filter
			if settings.MaxResponseTime > 0 && p.AvgResponseTime > settings.MaxResponseTime {
				continue
			}

			// Min success rate filter
			if settings.MinSuccessRate > 0 && p.Requests > 0 {
				successRate := (float64(p.SuccessfulRequests) / float64(p.Requests)) * 100
				if successRate < settings.MinSuccessRate {
					continue
				}
			}
		}

		proxies = append(proxies, &p)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to load proxies: %w", err)
	}

	if len(proxies) == 0 {
		return b.withoutDeleted(ctx)
	}

	return proxies, nil
}

// withoutDeleted is the list to go on with when no proxy is live: the current
// one, because a success is what brings a failed proxy back, but never a proxy
// that was deleted since.
func (b *BaseSelector) withoutDeleted(ctx context.Context) ([]*models.Proxy, error) {
	b.mu.RLock()
	current := b.proxies
	b.mu.RUnlock()
	if len(current) == 0 {
		return nil, errors.New("no active or idle proxies found matching filters")
	}
	ids := make([]int, len(current))
	for i, p := range current {
		ids[i] = p.ID
	}
	rows, err := b.repo.GetDB().Pool.Query(ctx, `SELECT id FROM proxies WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to load proxies: %w", err)
	}
	stored := make(map[int]bool, len(current))
	var id int
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error { stored[id] = true; return nil }); err != nil {
		return nil, fmt.Errorf("failed to load proxies: %w", err)
	}
	return slices.DeleteFunc(slices.Clone(current), func(p *models.Proxy) bool { return !stored[p.ID] }), nil
}

// NewProxySelector creates a proxy selector based on settings
func NewProxySelector(repo *repository.ProxyRepository, settings *models.RotationSettings) (ProxySelector, error) {
	switch settings.Method {
	case "random":
		return NewRandomSelector(repo, settings), nil
	case "roundrobin", "round-robin":
		return NewRoundRobinSelector(repo, settings), nil
	case "least_conn", "least-conn", "least_connections":
		return NewLeastConnectionsSelector(repo, settings), nil
	case "time_based", "time-based":
		interval := settings.TimeBased.Interval
		if interval <= 0 {
			interval = 120 // Default 2 minutes
		}
		return NewTimeBasedSelector(repo, settings, interval), nil
	default:
		// Default to random
		return NewRandomSelector(repo, settings), nil
	}
}
