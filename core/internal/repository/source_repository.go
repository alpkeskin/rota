package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/jackc/pgx/v5"
)

// SourceRepository handles proxy_sources database operations
type SourceRepository struct {
	db *database.DB
}

// NewSourceRepository creates a new SourceRepository
func NewSourceRepository(db *database.DB) *SourceRepository {
	return &SourceRepository{db: db}
}

// columns returned by every SELECT — keep in lock-step with scanSource().
const sourceColumns = `
	id, name, url, protocol, COALESCE(provider, ''), provider_config,
	enabled, interval_minutes,
	last_fetched_at, last_count, last_total, last_error,
	cleanup_enabled, cleanup_days,
	created_at, updated_at,
	balance, balance_checked_at, balance_error
`

// scanSource scans a single row into ProxySource. row can be pgx.Row or pgx.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanSource(r rowScanner, s *models.ProxySource) error {
	return r.Scan(
		&s.ID, &s.Name, &s.URL, &s.Protocol, &s.Provider, &s.ProviderConfig, &s.Enabled,
		&s.IntervalMinutes, &s.LastFetchedAt, &s.LastCount, &s.LastTotal, &s.LastError,
		&s.CleanupEnabled, &s.CleanupDays,
		&s.CreatedAt, &s.UpdatedAt,
		&s.Balance, &s.BalanceCheckedAt, &s.BalanceError,
	)
}

// List returns all proxy sources
func (r *SourceRepository) List(ctx context.Context) ([]models.ProxySource, error) {
	query := `SELECT ` + sourceColumns + ` FROM proxy_sources ORDER BY created_at DESC`
	rows, err := r.db.Pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list sources: %w", err)
	}
	defer rows.Close()

	var sources []models.ProxySource
	for rows.Next() {
		var s models.ProxySource
		if err := scanSource(rows, &s); err != nil {
			return nil, fmt.Errorf("failed to scan source: %w", err)
		}
		sources = append(sources, s)
	}
	if sources == nil {
		sources = []models.ProxySource{}
	}
	return sources, nil
}

// GetByID returns a source by ID
func (r *SourceRepository) GetByID(ctx context.Context, id int) (*models.ProxySource, error) {
	query := `SELECT ` + sourceColumns + ` FROM proxy_sources WHERE id = $1`
	var s models.ProxySource
	err := scanSource(r.db.Pool.QueryRow(ctx, query, id), &s)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get source: %w", err)
	}
	return &s, nil
}

// Create inserts a new source
func (r *SourceRepository) Create(ctx context.Context, req models.CreateProxySourceRequest) (*models.ProxySource, error) {
	// Default cleanup_days to 7 if cleanup is enabled but days not provided
	cleanupDays := req.CleanupDays
	if cleanupDays <= 0 {
		cleanupDays = 7
	}
	query := `
		INSERT INTO proxy_sources (
			name, url, protocol, enabled, interval_minutes,
			cleanup_enabled, cleanup_days, provider, provider_config
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9)
		RETURNING ` + sourceColumns
	var s models.ProxySource
	err := scanSource(r.db.Pool.QueryRow(ctx, query,
		req.Name, req.URL, req.Protocol, req.Enabled, req.IntervalMinutes,
		req.CleanupEnabled, cleanupDays, req.Provider, nullJSON(req.ProviderConfig),
	), &s)
	if err != nil {
		return nil, fmt.Errorf("failed to create source: %w", err)
	}
	return &s, nil
}

// Update modifies an existing source. Empty/zero fields are left unchanged.
func (r *SourceRepository) Update(ctx context.Context, id int, req models.UpdateProxySourceRequest) (*models.ProxySource, error) {
	query := `
		UPDATE proxy_sources SET
			name             = CASE WHEN $1 <> '' THEN $1 ELSE name END,
			url              = CASE WHEN $2 <> '' THEN $2 ELSE url END,
			protocol         = CASE WHEN $3 <> '' THEN $3 ELSE protocol END,
			enabled          = COALESCE($4, enabled),
			interval_minutes = CASE WHEN $5 > 0 THEN $5 ELSE interval_minutes END,
			cleanup_enabled  = COALESCE($6, cleanup_enabled),
			cleanup_days     = CASE WHEN $7 > 0 THEN $7 ELSE cleanup_days END,
			provider_config  = COALESCE($9, provider_config),
			updated_at       = NOW()
		WHERE id = $8
		RETURNING ` + sourceColumns
	var s models.ProxySource
	err := scanSource(r.db.Pool.QueryRow(ctx, query,
		req.Name, req.URL, req.Protocol, req.Enabled, req.IntervalMinutes,
		req.CleanupEnabled, req.CleanupDays, id, nullJSON(req.ProviderConfig),
	), &s)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update source: %w", err)
	}
	return &s, nil
}

// nullJSON maps an empty config to SQL NULL instead of invalid JSON.
func nullJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// Delete removes a source
func (r *SourceRepository) Delete(ctx context.Context, id int) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM proxy_sources WHERE id = $1`, id)
	return err
}

// UpdateFetchResult records the outcome of a fetch run.
// imported = newly created on this fetch; total = total parseable lines returned.
func (r *SourceRepository) UpdateFetchResult(ctx context.Context, id int, imported int, total int, fetchErr error) error {
	var errMsg *string
	if fetchErr != nil {
		s := fetchErr.Error()
		errMsg = &s
	}
	now := time.Now()
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE proxy_sources
		SET last_fetched_at = $1,
		    last_count      = $2,
		    last_total      = $3,
		    last_error      = $4,
		    updated_at      = NOW()
		WHERE id = $5
	`, now, imported, total, errMsg, id)
	return err
}

// MarkSeen updates last_seen_at=NOW() for all proxies belonging to sourceID
// whose address is in the given list. Called after every successful fetch.
func (r *SourceRepository) MarkSeen(ctx context.Context, sourceID int, addresses []string) error {
	if len(addresses) == 0 {
		return nil
	}
	_, err := r.db.Pool.Exec(ctx, `
		UPDATE proxies
		SET last_seen_at = NOW()
		WHERE source_id = $1
		  AND address = ANY($2::text[])
	`, sourceID, addresses)
	return err
}

// DeleteStaleForSource hard-deletes proxies belonging to sourceID whose
// last_seen_at is older than maxAgeDays days. Returns the number deleted.
func (r *SourceRepository) DeleteStaleForSource(ctx context.Context, sourceID int, maxAgeDays int) (int, error) {
	if maxAgeDays <= 0 {
		return 0, nil
	}
	tag, err := r.db.Pool.Exec(ctx, `
		DELETE FROM proxies
		WHERE source_id = $1
		  AND last_seen_at IS NOT NULL
		  AND last_seen_at < NOW() - make_interval(days => $2)
	`, sourceID, maxAgeDays)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// GetDueForFetch returns sources that are enabled and overdue for refresh
func (r *SourceRepository) GetDueForFetch(ctx context.Context) ([]models.ProxySource, error) {
	query := `
		SELECT ` + sourceColumns + `
		FROM proxy_sources
		WHERE enabled = true
		  AND (last_fetched_at IS NULL
		       OR last_fetched_at + (interval_minutes * interval '1 minute') <= NOW())
		ORDER BY last_fetched_at ASC NULLS FIRST
	`
	rows, err := r.db.Pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to query due sources: %w", err)
	}
	defer rows.Close()

	var sources []models.ProxySource
	for rows.Next() {
		var s models.ProxySource
		if err := scanSource(rows, &s); err != nil {
			return nil, err
		}
		sources = append(sources, s)
	}
	return sources, nil
}

// SetBalance records a balance check. A failed check keeps the last good
// balance and only sets balance_error.
func (r *SourceRepository) SetBalance(ctx context.Context, id int, meters []providers.Meter, checkErr error) error {
	var err error
	if checkErr != nil {
		_, err = r.db.Pool.Exec(ctx, `UPDATE proxy_sources SET balance_error = $2, balance_checked_at = NOW() WHERE id = $1`, id, checkErr.Error())
	} else {
		_, err = r.db.Pool.Exec(ctx, `UPDATE proxy_sources SET balance = $2, balance_error = NULL, balance_checked_at = NOW() WHERE id = $1`, id, meters)
	}
	if err != nil {
		return fmt.Errorf("set balance: %w", err)
	}
	return nil
}

const alertRuleColumns = `id, source_id, meter_key, below, enabled, webhook_url, webhook_method, cooldown_minutes, last_fired_at`

func scanAlertRule(r rowScanner, a *models.SourceAlertRule) error {
	return r.Scan(&a.ID, &a.SourceID, &a.MeterKey, &a.Below, &a.Enabled, &a.WebhookURL, &a.WebhookMethod, &a.CooldownMinutes, &a.LastFiredAt)
}

// ListAlertRules returns a source's low-balance rules.
func (r *SourceRepository) ListAlertRules(ctx context.Context, sourceID int) ([]models.SourceAlertRule, error) {
	rows, err := r.db.Pool.Query(ctx, `SELECT `+alertRuleColumns+` FROM source_alert_rules WHERE source_id = $1 ORDER BY meter_key`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("list alert rules: %w", err)
	}
	defer rows.Close()
	rules := []models.SourceAlertRule{}
	for rows.Next() {
		var a models.SourceAlertRule
		if err := scanAlertRule(rows, &a); err != nil {
			return nil, fmt.Errorf("scan alert rule: %w", err)
		}
		rules = append(rules, a)
	}
	return rules, rows.Err()
}

// UpsertAlertRule creates or replaces the rule for (source, meter). A
// replaced rule keeps its last_fired_at, so editing doesn't re-fire at once.
func (r *SourceRepository) UpsertAlertRule(ctx context.Context, sourceID int, meterKey string, req models.UpsertSourceAlertRuleRequest) (*models.SourceAlertRule, error) {
	var a models.SourceAlertRule
	err := scanAlertRule(r.db.Pool.QueryRow(ctx, `
		INSERT INTO source_alert_rules (source_id, meter_key, below, enabled, webhook_url, webhook_method, cooldown_minutes)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (source_id, meter_key) DO UPDATE SET
			below = EXCLUDED.below, enabled = EXCLUDED.enabled, webhook_url = EXCLUDED.webhook_url,
			webhook_method = EXCLUDED.webhook_method, cooldown_minutes = EXCLUDED.cooldown_minutes, updated_at = NOW()
		RETURNING `+alertRuleColumns,
		sourceID, meterKey, req.Below, req.Enabled, req.WebhookURL, req.WebhookMethod, req.CooldownMinutes), &a)
	if err != nil {
		return nil, fmt.Errorf("upsert alert rule: %w", err)
	}
	return &a, nil
}

// DeleteAlertRule removes a rule; false when there was none.
func (r *SourceRepository) DeleteAlertRule(ctx context.Context, sourceID int, meterKey string) (bool, error) {
	tag, err := r.db.Pool.Exec(ctx, `DELETE FROM source_alert_rules WHERE source_id = $1 AND meter_key = $2`, sourceID, meterKey)
	if err != nil {
		return false, fmt.Errorf("delete alert rule: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// MarkAlertFired records when a rule last sent its webhook.
func (r *SourceRepository) MarkAlertFired(ctx context.Context, ruleID int, at time.Time) error {
	if _, err := r.db.Pool.Exec(ctx, `UPDATE source_alert_rules SET last_fired_at = $2 WHERE id = $1`, ruleID, at); err != nil {
		return fmt.Errorf("mark alert fired: %w", err)
	}
	return nil
}
