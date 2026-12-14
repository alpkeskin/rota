package services

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// ProxyChecker is the part of proxy.HealthChecker pool checks use, so pool and
// global checks share one set of rules (settings, consecutive failures).
type ProxyChecker interface {
	CheckProxies(ctx context.Context, proxies []*models.Proxy, checkURL string, workers int, immediate bool,
		onProgress func(checked, active, failed int)) ([]models.ProxyTestResult, error)
}

// PoolService manages proxy pools: auto-sync by geo, health checks, rotation state
type PoolService struct {
	poolRepo  *repository.PoolRepository
	proxyRepo *repository.ProxyRepository
	checker   ProxyChecker
	logger    *logger.Logger

	// per-pool rotation state (roundrobin index, stick counters)
	mu          sync.Mutex
	rrIndex     map[int]int       // pool_id -> current roundrobin index
	stickCur    map[int]int       // pool_id -> current proxy index in stick mode
	stickCount  map[int]int       // pool_id -> requests served on current proxy
	lastCronRun map[int]time.Time // pool_id -> last scheduled health-check run
	running     map[int]bool      // pool_id -> scheduled health check in flight
}

// NewPoolService creates a new PoolService
func NewPoolService(
	poolRepo *repository.PoolRepository,
	proxyRepo *repository.ProxyRepository,
	checker ProxyChecker,
	log *logger.Logger,
) *PoolService {
	return &PoolService{
		poolRepo:    poolRepo,
		proxyRepo:   proxyRepo,
		checker:     checker,
		logger:      log,
		rrIndex:     make(map[int]int),
		stickCur:    make(map[int]int),
		stickCount:  make(map[int]int),
		lastCronRun: make(map[int]time.Time),
		running:     make(map[int]bool),
	}
}

// Start launches background cron-like goroutine for pool health checks and auto-sync
func (ps *PoolService) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		ps.logger.Info("pool service started")
		for {
			select {
			case <-ticker.C:
				ps.runScheduledHealthChecks(ctx)
				ps.runAutoSync(ctx)
			case <-ctx.Done():
				ps.logger.Info("pool service stopped")
				return
			}
		}
	}()
}

// runScheduledHealthChecks fires health checks for pools whose cron is due
func (ps *PoolService) runScheduledHealthChecks(ctx context.Context) {
	pools, err := ps.poolRepo.GetAllEnabledWithHC(ctx)
	if err != nil {
		ps.logger.Error("failed to load pools for scheduled health check", "error", err)
		return
	}
	for _, pool := range pools {
		if ps.claimRun(pool.ID, pool.HealthCheckCron) {
			poolCopy := pool
			go func(p models.ProxyPool) {
				defer ps.finishRun(p.ID)
				if _, err := ps.HealthCheckPool(ctx, p.ID, p.HealthCheckURL, 20); err != nil {
					ps.logger.Error("scheduled pool health check failed", "pool_id", p.ID, "error", err)
				}
			}(poolCopy)
		}
	}
}

// runAutoSync re-builds membership of auto_sync pools from geo/isp/tag filters
func (ps *PoolService) runAutoSync(ctx context.Context) {
	pools, err := ps.poolRepo.List(ctx)
	if err != nil {
		return
	}
	for _, pool := range pools {
		if pool.AutoSync && pool.Enabled && pool.SyncMode != "manual" {
			poolCopy := pool
			total, newIDs, err := ps.poolRepo.SyncPoolByFilters(ctx, poolCopy)
			if err != nil {
				ps.logger.Warn("auto-sync pool failed", "pool_id", poolCopy.ID, "error", err)
				continue
			}
			// If new proxies joined the pool during this sync, test them
			// immediately instead of waiting up to ~30min for the next scheduled
			// pool health check. Without this, a newly-bought proxy that lands
			// in a pool stays 'idle' for half an hour.
			if len(newIDs) > 0 {
				ps.logger.Info("auto-sync added new proxies to pool",
					"pool_id", poolCopy.ID, "added", len(newIDs), "total", total)
				newCopy := append([]int(nil), newIDs...)
				go func(p models.ProxyPool, ids []int) {
					hcCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
					defer cancel()
					if err := ps.checkProxiesByIDs(hcCtx, p.HealthCheckURL, ids, 20); err != nil {
						ps.logger.Warn("auto-HC on new pool members failed",
							"pool_id", p.ID, "error", err)
					}
				}(poolCopy, newCopy)
			}
		}
	}
}

// SyncPool re-builds the membership of a single pool from all its filters (geo+isp+tag).
// Returns total pool size after sync. Newly-added members get an immediate
// scoped health check in the background so they're not left as `idle` when
// the user expands the pool (e.g. adds a new country filter).
func (ps *PoolService) SyncPool(ctx context.Context, poolID int) (int, error) {
	pool, err := ps.poolRepo.GetByID(ctx, poolID)
	if err != nil || pool == nil {
		return 0, fmt.Errorf("pool not found")
	}
	total, newIDs, err := ps.poolRepo.SyncPoolByFilters(ctx, *pool)
	if err != nil {
		return total, err
	}
	if len(newIDs) > 0 {
		ps.logger.Info("manual sync added new proxies to pool",
			"pool_id", poolID, "added", len(newIDs), "total", total)
		newCopy := append([]int(nil), newIDs...)
		go func(p models.ProxyPool, ids []int) {
			hcCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err := ps.checkProxiesByIDs(hcCtx, p.HealthCheckURL, ids, 20); err != nil {
				ps.logger.Warn("auto-HC on new pool members failed (manual sync)",
					"pool_id", p.ID, "error", err)
			}
		}(*pool, newCopy)
	}
	return total, nil
}

// checkProxiesByIDs runs a health check on the specified proxy IDs only.
// Used by auto-sync to test newly-added pool members immediately instead of
// waiting for the next scheduled */30 cron tick.
func (ps *PoolService) checkProxiesByIDs(ctx context.Context, checkURL string, proxyIDs []int, workers int) error {
	if len(proxyIDs) == 0 {
		return nil
	}

	// Load the proxy rows for the given IDs
	rows, err := ps.proxyRepo.GetDB().Pool.Query(ctx, `
		SELECT id, address, protocol, username, password, status
		FROM proxies
		WHERE id = ANY($1::int[])
	`, proxyIDs)
	if err != nil {
		return fmt.Errorf("failed to load proxies by ids: %w", err)
	}
	defer rows.Close()

	var proxies []*models.Proxy
	for rows.Next() {
		var p models.Proxy
		if err := rows.Scan(&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Password, &p.Status); err != nil {
			return err
		}
		proxies = append(proxies, &p)
	}
	if len(proxies) == 0 {
		return nil
	}

	if _, err := ps.checker.CheckProxies(ctx, proxies, checkURL, workers, false, nil); err != nil {
		return err
	}

	ps.logger.Info("auto-HC on new pool members completed",
		"count", len(proxies), "url", checkURL)
	return nil
}

// HealthCheckPool runs a scheduled (background) check of a pool's proxies.
func (ps *PoolService) HealthCheckPool(ctx context.Context, poolID int, checkURL string, workers int) (*models.PoolHealthCheckResult, error) {
	return ps.HealthCheckPoolWithProgress(ctx, poolID, checkURL, workers, false, nil)
}

// HealthCheckPoolWithProgress checks a pool's proxies against checkURL (empty =
// the pool's URL, then the settings URL), calling progressFn after each one.
// immediate is true for a check the user started: results apply at once.
func (ps *PoolService) HealthCheckPoolWithProgress(
	ctx context.Context,
	poolID int,
	checkURL string,
	workers int,
	immediate bool,
	progressFn func(checked, active, failed int),
) (*models.PoolHealthCheckResult, error) {
	pool, err := ps.poolRepo.GetByID(ctx, poolID)
	if err != nil || pool == nil {
		return nil, fmt.Errorf("pool not found")
	}
	if checkURL == "" {
		checkURL = pool.HealthCheckURL
	}

	members, err := ps.poolRepo.GetProxies(ctx, poolID)
	if err != nil {
		return nil, fmt.Errorf("failed to get pool proxies: %w", err)
	}
	proxies := make([]*models.Proxy, len(members))
	for i := range members {
		proxies[i] = members[i].ToProxy()
	}

	startedAt := time.Now()
	results, err := ps.checker.CheckProxies(ctx, proxies, checkURL, workers, immediate, progressFn)
	if err != nil {
		return nil, err
	}
	result := &models.PoolHealthCheckResult{
		PoolID:     poolID,
		PoolName:   pool.Name,
		Checked:    len(results),
		Results:    results,
		StartedAt:  startedAt,
		FinishedAt: time.Now(),
	}
	for _, r := range results {
		if r.Status == "active" {
			result.Active++
		} else {
			result.Failed++
		}
	}

	ps.logger.Info("pool health check done",
		"pool_id", poolID, "checked", result.Checked,
		"active", result.Active, "failed", result.Failed, "url", checkURL)
	return result, nil
}

// cronInterval parses a "*/N * * * *" (every N minutes) cron expression into a
// duration. Any other / unparseable expression falls back to 30 minutes.
func cronInterval(cron string) time.Duration {
	cron = strings.TrimSpace(cron)
	if strings.HasPrefix(cron, "*/") {
		parts := strings.Fields(cron)
		if len(parts) == 5 {
			var n int
			if _, err := fmt.Sscanf(parts[0][2:], "%d", &n); err == nil && n > 0 {
				return time.Duration(n) * time.Minute
			}
		}
	}
	// Default: every 30 minutes
	return 30 * time.Minute
}

// claimRun reports whether the pool's scheduled check should start now: its
// cron is due and no earlier run is still going (a big pool can take longer
// than its interval). A claimed run must be released with finishRun.
func (ps *PoolService) claimRun(poolID int, cron string) bool {
	ps.mu.Lock()
	running := ps.running[poolID]
	ps.mu.Unlock()
	if running || !ps.cronDue(poolID, cron) {
		return false
	}
	ps.mu.Lock()
	ps.running[poolID] = true
	ps.mu.Unlock()
	return true
}

// finishRun releases a run claimed by claimRun.
func (ps *PoolService) finishRun(poolID int) {
	ps.mu.Lock()
	delete(ps.running, poolID)
	ps.mu.Unlock()
}

// cronDue reports whether the pool's health-check cron is due to fire, based on
// how long it's been since it last ran. When it returns true it records "now"
// as the pool's last-run time, so a due pool fires at most once per interval
// (instead of repeatedly within the same minute or firing on every tick).
func (ps *PoolService) cronDue(poolID int, cron string) bool {
	interval := cronInterval(cron)
	now := time.Now()

	ps.mu.Lock()
	defer ps.mu.Unlock()
	if last, ok := ps.lastCronRun[poolID]; ok && now.Sub(last) < interval {
		return false
	}
	ps.lastCronRun[poolID] = now
	return true
}
