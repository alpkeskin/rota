package proxy

import (
	"context"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// quarantineChecker is the subset of HealthChecker the quarantine monitor
// uses; an interface keeps the monitor testable with a stub.
type quarantineChecker interface {
	CheckProxies(ctx context.Context, proxies []*models.Proxy, checkURL string, workers int, immediate bool,
		onProgress func(checked, active, failed int)) ([]models.ProxyTestResult, error)
}

// QuarantineMonitor periodically re-checks quarantined proxies so recovered
// ones return to rotation quickly (and dead ones escalate to 'failed'),
// instead of waiting for the slow pool health-check cron. It reuses the
// shared HealthChecker rules (same URL/settings as pool checks); the
// quarantine hysteresis lives in RecordHealthCheck, so every check type —
// this monitor, pool crons, manual tests — advances the same state machine.
type QuarantineMonitor struct {
	checker      quarantineChecker
	repo         *repository.ProxyRepository
	settingsRepo *repository.SettingsRepository
	logger       *logger.Logger
}

// NewQuarantineMonitor creates a new quarantine monitor.
func NewQuarantineMonitor(
	checker quarantineChecker,
	repo *repository.ProxyRepository,
	settingsRepo *repository.SettingsRepository,
	log *logger.Logger,
) *QuarantineMonitor {
	return &QuarantineMonitor{
		checker:      checker,
		repo:         repo,
		settingsRepo: settingsRepo,
		logger:       log,
	}
}

// Start runs the re-check loop until ctx is cancelled. The interval is read
// from settings on every tick, so a settings reload takes effect without a
// restart.
func (m *QuarantineMonitor) Start(ctx context.Context) {
	go func() {
		m.logger.Info("quarantine monitor started")
		for {
			timer := time.NewTimer(m.tickInterval(ctx))
			select {
			case <-ctx.Done():
				timer.Stop()
				m.logger.Info("quarantine monitor stopped")
				return
			case <-timer.C:
				m.runOnce(ctx)
			}
		}
	}()
}

// tickInterval returns the configured re-check interval (60s fallback when the
// setting is missing or out of range).
func (m *QuarantineMonitor) tickInterval(ctx context.Context) time.Duration {
	const fallback = 60 * time.Second
	all, err := m.settingsRepo.GetAll(ctx)
	if err != nil || all.Quarantine.RecheckIntervalSeconds < 5 {
		return fallback
	}
	return time.Duration(all.Quarantine.RecheckIntervalSeconds) * time.Second
}

// runOnce re-checks every quarantined proxy once.
func (m *QuarantineMonitor) runOnce(ctx context.Context) {
	all, err := m.settingsRepo.GetAll(ctx)
	if err != nil {
		m.logger.Error("quarantine re-check: failed to load settings", "error", err)
		return
	}
	if !all.Quarantine.Enabled {
		return
	}

	proxies, err := m.listQuarantined(ctx)
	if err != nil {
		m.logger.Error("quarantine re-check: failed to list quarantined proxies", "error", err)
		return
	}
	if len(proxies) == 0 {
		return
	}

	m.logger.Info("quarantine re-check running", "count", len(proxies))
	results, err := m.checker.CheckProxies(ctx, proxies, "", 20, false, nil)
	if err != nil {
		m.logger.Error("quarantine re-check failed", "error", err)
		return
	}

	// The check results report the test outcome; the state-machine transition
	// (recovery/escalation) only becomes visible in the DB afterwards.
	statuses, err := m.statusesByID(ctx, proxies)
	if err != nil {
		m.logger.Error("quarantine re-check: failed to read post-check statuses", "error", err)
		return
	}
	for i, r := range results {
		switch statuses[i] {
		case "active":
			m.logger.Info("proxy left quarantine", "proxy_id", r.ID, "address", r.Address)
		case "failed":
			m.logger.Warn("quarantined proxy escalated to failed", "proxy_id", r.ID, "address", r.Address)
		}
	}
}

// statusesByID returns the current status of each proxy, in input order.
func (m *QuarantineMonitor) statusesByID(ctx context.Context, proxies []*models.Proxy) ([]string, error) {
	ids := make([]any, len(proxies))
	for i, p := range proxies {
		ids[i] = p.ID
	}
	rows, err := m.repo.GetDB().Pool.Query(ctx,
		`SELECT id, status FROM proxies WHERE id = ANY($1::int[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := make(map[int]string, len(proxies))
	for rows.Next() {
		var id int
		var status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		byID[id] = status
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]string, len(proxies))
	for i, p := range proxies {
		out[i] = byID[p.ID]
	}
	return out, nil
}

// listQuarantined loads all proxies currently in quarantine.
func (m *QuarantineMonitor) listQuarantined(ctx context.Context) ([]*models.Proxy, error) {
	query := `
		SELECT
			id, address, protocol, username, password, status,
			requests, successful_requests, failed_requests,
			avg_response_time, last_check, last_error,
			quarantined_at, quarantine_successes, quarantine_failures,
			created_at, updated_at
		FROM proxies
		WHERE status = 'quarantined'
		ORDER BY id
	`

	rows, err := m.repo.GetDB().Pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	proxies := make([]*models.Proxy, 0)
	for rows.Next() {
		var p models.Proxy
		if err := rows.Scan(
			&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Password, &p.Status,
			&p.Requests, &p.SuccessfulRequests, &p.FailedRequests,
			&p.AvgResponseTime, &p.LastCheck, &p.LastError,
			&p.QuarantinedAt, &p.QuarantineSuccesses, &p.QuarantineFailures,
			&p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		proxies = append(proxies, &p)
	}
	return proxies, rows.Err()
}
