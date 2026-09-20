package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/checkstats"
	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// LogCleanupService handles automatic log cleanup and retention
const (
	purgeBatch = 10000
	// proxyRequestRetentionDays matches the TimescaleDB policy in migration 6.
	proxyRequestRetentionDays = 90
)

type LogCleanupService struct {
	db           *database.DB
	settingsRepo *repository.SettingsRepository
	logger       *logger.Logger
	stopChan     chan struct{}

	// mu guards ticker/interval, which are read by the worker goroutine and
	// written by Start/Stop/runCleanup/UpdateSettings.
	mu       sync.Mutex
	ticker   *time.Ticker
	interval time.Duration
}

// NewLogCleanupService creates a new log cleanup service
func NewLogCleanupService(
	db *database.DB,
	settingsRepo *repository.SettingsRepository,
	log *logger.Logger,
) *LogCleanupService {
	return &LogCleanupService{
		db:           db,
		settingsRepo: settingsRepo,
		logger:       log,
		stopChan:     make(chan struct{}),
	}
}

// Start starts the log cleanup service
func (s *LogCleanupService) Start(ctx context.Context) error {
	s.logger.Info("starting log cleanup service")

	// Get initial settings
	settings, err := s.settingsRepo.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to get settings: %w", err)
	}

	if !settings.LogRetention.Enabled {
		s.logger.Info("log cleanup is disabled")
		return nil
	}

	// Set initial interval
	interval := time.Duration(settings.LogRetention.CleanupIntervalHours) * time.Hour
	if interval <= 0 {
		interval = time.Hour
	}
	s.mu.Lock()
	s.ticker = time.NewTicker(interval)
	s.interval = interval
	tickC := s.ticker.C
	s.mu.Unlock()

	// Run cleanup immediately on start
	go func() {
		if err := s.runCleanup(ctx); err != nil {
			s.logger.Error("failed to run initial cleanup", "error", err)
		}
	}()

	// Start background worker. It reads from the ticker channel captured above;
	// interval changes are applied via Reset (which keeps the same channel),
	// never by reassigning the ticker out from under this goroutine.
	go s.worker(ctx, tickC)

	return nil
}

// Stop stops the log cleanup service
func (s *LogCleanupService) Stop() {
	s.logger.Info("stopping log cleanup service")
	close(s.stopChan)
	s.mu.Lock()
	if s.ticker != nil {
		s.ticker.Stop()
	}
	s.mu.Unlock()
}

// worker runs the cleanup job periodically. tickC is the ticker channel
// captured at start; it stays valid across Reset (interval changes) and Stop.
func (s *LogCleanupService) worker(ctx context.Context, tickC <-chan time.Time) {
	for {
		select {
		case <-tickC:
			if err := s.runCleanup(ctx); err != nil {
				s.logger.Error("cleanup job failed", "error", err)
			}
		case <-s.stopChan:
			s.logger.Info("log cleanup worker stopped")
			return
		case <-ctx.Done():
			s.logger.Info("log cleanup worker context cancelled")
			return
		}
	}
}

// runCleanup performs the actual cleanup
func (s *LogCleanupService) runCleanup(ctx context.Context) error {
	s.logger.Info("running log cleanup")
	startedAt := time.Now()

	// Get current settings
	settings, err := s.settingsRepo.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to get settings: %w", err)
	}

	if !settings.LogRetention.Enabled {
		s.logger.Info("log cleanup is disabled, skipping")
		return nil
	}

	// Plain PostgreSQL has no retention/compression policies: delete in batches.
	if !s.db.HasTimescale() {
		repo := repository.NewLogRepository(s.db)
		if n, err := repo.PurgeOlderThan(ctx, "logs", settings.LogRetention.RetentionDays, purgeBatch); err != nil {
			s.logger.Error("failed to purge old logs", "error", err)
		} else {
			s.logger.Info("purged old logs", "rows", n)
		}
		if n, err := repo.PurgeOlderThan(ctx, "proxy_requests", proxyRequestRetentionDays, purgeBatch); err != nil {
			s.logger.Error("failed to purge old proxy requests", "error", err)
		} else {
			s.logger.Info("purged old proxy requests", "rows", n)
		}
		return nil
	}

	// Update retention policy
	lastError := ""
	if err := s.updateRetentionPolicy(ctx, settings.LogRetention); err != nil {
		s.logger.Error("failed to update retention policy", "error", err)
		lastError = err.Error()
		// Don't return error, continue with other tasks
	}

	// Update compression policy
	if err := s.updateCompressionPolicy(ctx, settings.LogRetention); err != nil {
		s.logger.Error("failed to update compression policy", "error", err)
		lastError = err.Error()
		// Don't return error, continue with other tasks
	}

	// Update ticker if the configured interval actually changed vs. the one the
	// ticker is currently running at (stored in s.interval).
	newInterval := time.Duration(settings.LogRetention.CleanupIntervalHours) * time.Hour
	if newInterval <= 0 {
		newInterval = time.Hour
	}
	s.mu.Lock()
	if s.ticker != nil && newInterval != s.interval {
		s.ticker.Reset(newInterval)
		s.interval = newInterval
		s.logger.Info("updated cleanup interval", "hours", settings.LogRetention.CleanupIntervalHours)
	}
	s.mu.Unlock()

	// Record the run for the cleanup metrics snapshot.
	now := time.Now()
	nextRun := now.Add(newInterval)
	status := checkstats.CleanupStatusOK
	if lastError != "" {
		status = checkstats.CleanupStatusError
	}
	checkstats.RecordLogCleanup(checkstats.LogCleanupSnapshot{
		Enabled:              true,
		LastRunAt:            &now,
		LastStatus:           status,
		LastDurationMs:       now.Sub(startedAt).Milliseconds(),
		NextRunAt:            &nextRun,
		RetentionDays:        settings.LogRetention.RetentionDays,
		CompressionAfterDays: settings.LogRetention.CompressionAfterDays,
		LastError:            lastError,
	})

	s.logger.Info("log cleanup completed",
		"retention_days", settings.LogRetention.RetentionDays,
		"compression_after_days", settings.LogRetention.CompressionAfterDays,
	)

	return nil
}

// updateRetentionPolicy updates the TimescaleDB retention policy
func (s *LogCleanupService) updateRetentionPolicy(ctx context.Context, config models.LogRetentionSettings) error {
	query := `
		SELECT remove_retention_policy('logs', if_exists => true);
		SELECT add_retention_policy('logs', INTERVAL '%d days', if_not_exists => true);
	`
	sql := fmt.Sprintf(query, config.RetentionDays)

	if _, err := s.db.Pool.Exec(ctx, sql); err != nil {
		return fmt.Errorf("failed to update retention policy: %w", err)
	}

	s.logger.Info("updated retention policy", "retention_days", config.RetentionDays)
	return nil
}

// updateCompressionPolicy updates the TimescaleDB compression policy
func (s *LogCleanupService) updateCompressionPolicy(ctx context.Context, config models.LogRetentionSettings) error {
	// Remove existing compression policy
	removeQuery := `SELECT remove_compression_policy('logs', if_exists => true);`
	if _, err := s.db.Pool.Exec(ctx, removeQuery); err != nil {
		return fmt.Errorf("failed to remove compression policy: %w", err)
	}

	// Add new compression policy
	addQuery := fmt.Sprintf(`
		SELECT add_compression_policy('logs', INTERVAL '%d days', if_not_exists => true);
	`, config.CompressionAfterDays)

	if _, err := s.db.Pool.Exec(ctx, addQuery); err != nil {
		return fmt.Errorf("failed to add compression policy: %w", err)
	}

	s.logger.Info("updated compression policy", "compression_after_days", config.CompressionAfterDays)
	return nil
}

// UpdateSettings updates the cleanup service with new settings
func (s *LogCleanupService) UpdateSettings(ctx context.Context) error {
	settings, err := s.settingsRepo.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to get settings: %w", err)
	}

	if !settings.LogRetention.Enabled {
		s.logger.Info("log cleanup disabled")
		s.mu.Lock()
		if s.ticker != nil {
			s.ticker.Stop()
		}
		s.mu.Unlock()
		return nil
	}

	interval := time.Duration(settings.LogRetention.CleanupIntervalHours) * time.Hour
	if interval <= 0 {
		interval = time.Hour
	}

	s.mu.Lock()
	if s.ticker != nil {
		// Reset the existing ticker (keeps the same channel the worker reads)
		// instead of reassigning it out from under the worker goroutine.
		s.ticker.Reset(interval)
		s.interval = interval
		s.mu.Unlock()
	} else {
		// No ticker yet (service was started while disabled): create one and
		// start a worker bound to its channel.
		s.ticker = time.NewTicker(interval)
		s.interval = interval
		tickC := s.ticker.C
		s.mu.Unlock()
		go s.worker(ctx, tickC)
	}

	// Run cleanup immediately
	go func() {
		if err := s.runCleanup(ctx); err != nil {
			s.logger.Error("failed to run cleanup after settings update", "error", err)
		}
	}()

	return nil
}
