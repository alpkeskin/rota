package services

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/proxy"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/gammazero/workerpool"
)

// ProxyChecker is the part of proxy.HealthChecker pool checks use, so pool and
// global checks share one set of rules (settings, consecutive failures).
type ProxyChecker interface {
	CheckProxies(ctx context.Context, proxies []*models.Proxy, checkURL string, workers int, immediate bool,
		onProgress func(checked, active, failed int)) ([]models.ProxyTestResult, error)
}

// PoolService manages proxy pools: auto-sync by geo, health checks, rotation state
// hcResultRecorder is the subset of proxy.ResultWriter used by pool sweeps to
// persist check results in batches (kind=pool).
type hcResultRecorder interface {
	Record(rec proxy.CheckResultRecord)
	Drain(ctx context.Context)
}

type PoolService struct {
	poolRepo  *repository.PoolRepository
	proxyRepo *repository.ProxyRepository
	checker   ProxyChecker
	logger    *logger.Logger
	hcResults hcResultRecorder
	// hcBodyStrategy returns the global health-check body-validation strategy
	// (normalized; empty → built-in IP check) so pool sweeps apply the same
	// body validation as HealthChecker.CheckProxy. Nil disables the check
	// (tests / legacy wiring).
	hcBodyStrategy func() proxy.BodyStrategy

	// per-pool rotation state (roundrobin index, stick counters)
	mu          sync.Mutex
	rrIndex     map[int]int       // pool_id -> current roundrobin index
	stickCur    map[int]int       // pool_id -> current proxy index in stick mode
	stickCount  map[int]int       // pool_id -> requests served on current proxy
	lastCronRun map[int]time.Time // pool_id -> last scheduled health-check run
	running     map[int]bool      // pool_id -> scheduled health check in flight
}

// SetHealthCheckResultWriter routes pool-sweep check results through the
// shared batched result writer. When unset, pool checks persist synchronously
// (legacy behavior, kept for tests).
func (ps *PoolService) SetHealthCheckResultWriter(w hcResultRecorder) {
	ps.hcResults = w
}

// SetHealthCheckBodyStrategy wires the global body-validation strategy
// provider into pool sweeps. The provider is called per check, so strategy
// changes in settings take effect on the next sweep without a restart.
func (ps *PoolService) SetHealthCheckBodyStrategy(fn func() proxy.BodyStrategy) {
	ps.hcBodyStrategy = fn
}

// bodyStrategy returns the current global body-validation strategy.
func (ps *PoolService) bodyStrategy() proxy.BodyStrategy {
	if ps.hcBodyStrategy == nil {
		return proxy.BodyStrategy{}
	}
	return ps.hcBodyStrategy()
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

	wp := workerpool.New(workers)
	for _, p := range proxies {
		p := p
		wp.Submit(func() {
			if !ps.tryAcquireCheck(p.ID, "") {
				return
			}
			defer ps.releaseCheck(p.ID, "")
			ps.checkOneProxy(ctx, p, checkURL)
		})
	}

	ps.logger.Info("auto-HC on new pool members completed",
		"count", len(proxies), "url", checkURL)
	return nil
}

// HealthCheckPool runs a scheduled (background) check of a pool's proxies.
func (ps *PoolService) HealthCheckPool(ctx context.Context, poolID int, checkURL string, workers int) (*models.PoolHealthCheckResult, error) {
	return ps.HealthCheckPoolWithProgress(ctx, poolID, checkURL, workers, nil, "")
}

// tryAcquireCheck marks the proxy as in-flight for this job so overlapping
// bulk jobs skip it (in-flight dedup). The paired release is releaseCheck.
func (ps *PoolService) tryAcquireCheck(proxyID int, jobID string) bool {
	acquired, _ := proxy.InFlightCheckDedup().TryAcquire(proxyID, jobID)
	return acquired
}

// releaseCheck releases the in-flight slot for the proxy.
func (ps *PoolService) releaseCheck(proxyID int, jobID string) {
	proxy.InFlightCheckDedup().Release(proxyID, jobID)
}

// checkOneProxy performs a single proxy health check against the given URL.
// Uses a 10 second timeout (enough for alive proxies, fast fail for dead ones).
func (ps *PoolService) checkOneProxy(ctx context.Context, p *models.Proxy, targetURL string) models.ProxyTestResult {
	return ps.checkOneProxyTimeout(ctx, p, targetURL, 10*time.Second)
}

func (ps *PoolService) checkOneProxyTimeout(ctx context.Context, p *models.Proxy, targetURL string, timeout time.Duration) models.ProxyTestResult {
	start := time.Now()
	result := models.ProxyTestResult{
		ID:       p.ID,
		Address:  p.Address,
		TestedAt: start,
	}

	transport, err := proxy.CreateProxyTransport(p)
	if err != nil {
		result.Status = "failed"
		msg := err.Error()
		result.Error = &msg
		ps.recordPoolResult(ctx, p.ID, false, msg)
		return result
	}

	// Use a fresh context with per-proxy timeout (don't inherit caller's ctx deadline)
	proxyCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse // don't follow redirects — just 200-399 is enough
		},
	}
	req, err := http.NewRequestWithContext(proxyCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		result.Status = "failed"
		msg := err.Error()
		result.Error = &msg
		ps.recordPoolResult(ctx, p.ID, false, msg)
		return result
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Rota/1.0)")

	resp, err := client.Do(req)
	dur := int(time.Since(start).Milliseconds())
	if err != nil {
		result.Status = "failed"
		msg := err.Error()
		result.Error = &msg
		ps.recordPoolResult(ctx, p.ID, false, msg)
		return result
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		// Validate the response body per the global strategy: catches proxies
		// that answer with a valid status code but junk (HTML captive-portal
		// pages, login screens) instead of the expected payload. The status
		// strategy skips body reading entirely.
		if bs := ps.bodyStrategy().Normalize(); bs.Strategy != models.StrategyStatus {
			body, err := proxy.ReadHCBody(resp.Body)
			if err != nil {
				result.Status = "failed"
				msg := fmt.Sprintf("failed to read response body: %v", err)
				result.Error = &msg
				ps.recordPoolResult(ctx, p.ID, false, msg)
				return result
			}
			if err := bs.Validate(body); err != nil {
				result.Status = "failed"
				msg := err.Error()
				result.Error = &msg
				ps.recordPoolResult(ctx, p.ID, false, msg)
				return result
			}
		}
		result.Status = "active"
		result.ResponseTime = &dur
		ps.recordPoolResult(ctx, p.ID, true, "")
	} else {
		result.Status = "failed"
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		result.Error = &msg
		ps.recordPoolResult(ctx, p.ID, false, msg)
	}
	return result
}

// drainResults flushes buffered pool check results before a sweep finishes,
// so the job's finish state reflects every result it produced.
func (ps *PoolService) drainResults(ctx context.Context) {
	if ps.hcResults != nil {
		ps.hcResults.Drain(ctx)
	}
}

// recordPoolResult persists one pool-sweep check result. With the batched
// result writer wired it is enqueued (kind=pool: immediate status semantics);
// without one it falls back to a direct synchronous status write.
func (ps *PoolService) recordPoolResult(ctx context.Context, proxyID int, success bool, errMsg string) {
	if ps.hcResults != nil {
		ps.hcResults.Record(proxy.CheckResultRecord{
			ProxyID:   proxyID,
			Success:   success,
			LastError: errMsg,
			Kind:      proxy.KindPool,
			Timestamp: time.Now(),
		})
		return
	}
	if success {
		ps.updateProxyStatus(ctx, proxyID, "active")
	} else {
		ps.updateProxyStatus(ctx, proxyID, "failed")
	}
}

// updateProxyStatus writes the new status to the DB
func (ps *PoolService) updateProxyStatus(ctx context.Context, proxyID int, status string) {
	if _, err := ps.proxyRepo.GetDB().Pool.Exec(ctx,
		`UPDATE proxies SET status = $1, last_check = NOW(), updated_at = NOW() WHERE id = $2`,
		status, proxyID); err != nil {
		ps.logger.Warn("failed to update proxy status",
			"proxy_id", proxyID, "status", status, "error", err)
	}
}

// HealthCheckPoolWithProgress is like HealthCheckPool but calls progressFn after each proxy finishes.
// progressFn receives (checked_so_far, active_so_far, failed_so_far). jobID
// identifies this run in the in-flight dedup registry.
func (ps *PoolService) HealthCheckPoolWithProgress(
	ctx context.Context,
	poolID int,
	checkURL string,
	workers int,
	progressFn func(checked, active, failed int),
	jobID string,
) (*models.PoolHealthCheckResult, error) {
	pool, err := ps.poolRepo.GetByID(ctx, poolID)
	if err != nil || pool == nil {
		return nil, fmt.Errorf("pool not found")
	}

	url := checkURL
	if url == "" {
		url = pool.HealthCheckURL
	}
	if workers <= 0 {
		workers = 20
	}

	proxies, err := ps.poolRepo.GetProxies(ctx, poolID)
	if err != nil {
		return nil, fmt.Errorf("failed to get pool proxies: %w", err)
	}

	startedAt := time.Now()
	wp := workerpool.New(workers)

	var (
		mu      sync.Mutex
		results []models.ProxyTestResult
		checked int
		active  int
		failed  int
		skipped int
	)

	for _, pp := range proxies {
		pp := pp
		wp.Submit(func() {
			if !ps.tryAcquireCheck(pp.ProxyID, jobID) {
				mu.Lock()
				skipped++
				mu.Unlock()
				return
			}
			defer ps.releaseCheck(pp.ProxyID, jobID)
			res := ps.checkOneProxyTimeout(ctx, pp.ToProxy(), url, 10*time.Second)

			mu.Lock()
			results = append(results, res)
			checked++
			if res.Status == "active" {
				active++
			} else {
				failed++
			}
			c, a, f := checked, active, failed
			mu.Unlock()

			if progressFn != nil {
				progressFn(c, a, f)
			}
		})
	}
	wp.StopWait()
	ps.drainResults(ctx)

	result := &models.PoolHealthCheckResult{
		PoolID:     poolID,
		PoolName:   pool.Name,
		Checked:    checked,
		Active:     active,
		Failed:     failed,
		Results:    results,
		StartedAt:  startedAt,
		FinishedAt: time.Now(),
	}

	ps.logger.Info("pool health check done",
		"pool_id", poolID, "checked", result.Checked,
		"active", result.Active, "failed", result.Failed,
		"skipped_inflight", skipped,
		"throughput_per_s", proxy.ChecksPerSecond(checked, time.Since(startedAt)),
		"url", url)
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
