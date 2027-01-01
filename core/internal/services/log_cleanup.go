package services

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// Start starts the log cleanup service. It looks at the settings every minute
// and runs when they changed or the cleanup interval has passed.
func (s *LogCleanupService) Start(ctx context.Context) {
	s.logger.Info("starting log cleanup service")
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		var applied models.LogRetentionSettings
		var lastRun time.Time
		for {
			if settings, err := s.settingsRepo.GetAll(ctx); err != nil {
				s.logger.Error("log cleanup: failed to get settings", "error", err)
			} else if cfg := settings.LogRetention; cfg != applied || time.Since(lastRun) >= cleanupInterval(cfg) {
				if err := s.runCleanup(ctx, cfg); err != nil {
					s.logger.Error("log cleanup failed", "error", err)
				} else {
					applied, lastRun = cfg, time.Now()
				}
			}
			select {
			case <-ticker.C:
			case <-s.stopChan:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
}

func cleanupInterval(cfg models.LogRetentionSettings) time.Duration {
	return max(time.Duration(cfg.CleanupIntervalHours)*time.Hour, time.Hour)
}

// Stop stops the log cleanup service
func (s *LogCleanupService) Stop() {
	s.logger.Info("stopping log cleanup service")
	close(s.stopChan)
}

// runCleanup applies cfg: it purges old rows on plain PostgreSQL and sets
// TimescaleDB's own policies otherwise. An error is retried a minute later.
func (s *LogCleanupService) runCleanup(ctx context.Context, cfg models.LogRetentionSettings) error {
	if !cfg.Enabled {
		s.logger.Info("log cleanup is disabled")
		if !s.db.HasTimescale() {
			return nil
		}
		// TimescaleDB runs the policy by itself, so skipping is not enough.
		_, err := s.db.Pool.Exec(ctx, `SELECT remove_retention_policy('logs', if_exists => true)`)
		return err
	}

	// Plain PostgreSQL has no retention/compression policies: delete in batches.
	if !s.db.HasTimescale() {
		repo := repository.NewLogRepository(s.db)
		if n, err := repo.PurgeOlderThan(ctx, "logs", cfg.RetentionDays, purgeBatch); err != nil {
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

	return errors.Join(s.updateRetentionPolicy(ctx, cfg), s.updateCompressionPolicy(ctx, cfg))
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
