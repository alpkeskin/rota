package database

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Migration represents a database migration
type Migration struct {
	Version     int
	Description string
	Up          string
	// TimescaleUp runs after Up, in the same transaction, only when the
	// timescaledb extension is available. Plain PostgreSQL skips it.
	TimescaleUp string
	Down        string
}

// migrations holds all database migrations
var migrations = []Migration{
	{
		Version:     1,
		Description: "Create initial schema",
		Up: `
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version INT PRIMARY KEY,
				description TEXT NOT NULL,
				applied_at TIMESTAMP NOT NULL DEFAULT NOW()
			);
		`,
		Down: `
			DROP TABLE IF EXISTS schema_migrations;
		`,
	},
	{
		Version:     2,
		Description: "Enable TimescaleDB extension",
		Up:          `SELECT 1;`,
		TimescaleUp: `
			CREATE EXTENSION IF NOT EXISTS timescaledb;
		`,
		Down: `
			DROP EXTENSION IF EXISTS timescaledb;
		`,
	},
	{
		Version:     3,
		Description: "Create proxies table",
		Up: `
			CREATE TABLE IF NOT EXISTS proxies (
				id SERIAL PRIMARY KEY,
				address VARCHAR(255) NOT NULL,
				protocol VARCHAR(20) NOT NULL DEFAULT 'http',
				username VARCHAR(255),
				password TEXT,
				status VARCHAR(20) NOT NULL DEFAULT 'idle',
				requests BIGINT NOT NULL DEFAULT 0,
				successful_requests BIGINT NOT NULL DEFAULT 0,
				failed_requests BIGINT NOT NULL DEFAULT 0,
				avg_response_time INTEGER DEFAULT 0,
				last_check TIMESTAMP,
				last_error TEXT,
				created_at TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMP NOT NULL DEFAULT NOW()
			);

			CREATE INDEX idx_proxies_address ON proxies(address);
			CREATE INDEX idx_proxies_status ON proxies(status);
			CREATE INDEX idx_proxies_protocol ON proxies(protocol);
		`,
		Down: `
			DROP INDEX IF EXISTS idx_proxies_protocol;
			DROP INDEX IF EXISTS idx_proxies_status;
			DROP INDEX IF EXISTS idx_proxies_address;
			DROP TABLE IF EXISTS proxies;
		`,
	},
	{
		Version:     4,
		Description: "Create settings table",
		Up: `
			CREATE TABLE IF NOT EXISTS settings (
				key VARCHAR(255) PRIMARY KEY,
				value JSONB NOT NULL,
				updated_at TIMESTAMP NOT NULL DEFAULT NOW()
			);

			-- Insert default settings
			-- Note: authentication settings are for PROXY server (port 8000), not dashboard/API
			INSERT INTO settings (key, value) VALUES
			('authentication', '{"enabled": false, "username": "", "password": ""}'::jsonb),
			('rotation', '{"method": "random", "time_based": {"interval": 120}, "remove_unhealthy": true, "fallback": true, "fallback_max_retries": 10, "follow_redirect": false, "timeout": 90, "retries": 3}'::jsonb),
			('rate_limit', '{"enabled": false, "interval": 1, "max_requests": 100}'::jsonb),
			('healthcheck', '{"timeout": 60, "workers": 20, "url": "https://api.ipify.org", "status": 200, "headers": ["User-Agent: Rota-HealthCheck/1.0"]}'::jsonb),
			('log_retention', '{"enabled": true, "retention_days": 30, "compression_after_days": 7, "cleanup_interval_hours": 24}'::jsonb)
			ON CONFLICT (key) DO NOTHING;
		`,
		Down: `
			DROP TABLE IF EXISTS settings;
		`,
	},
	{
		Version:     5,
		Description: "Create logs table as hypertable",
		Up: `
			CREATE TABLE IF NOT EXISTS logs (
				id BIGSERIAL,
				timestamp TIMESTAMP NOT NULL DEFAULT NOW(),
				level VARCHAR(20) NOT NULL,
				message TEXT NOT NULL,
				details TEXT,
				metadata JSONB
			);

			-- Create indexes
			CREATE INDEX idx_logs_level ON logs(level, timestamp DESC);
			CREATE INDEX idx_logs_timestamp ON logs(timestamp DESC);
		`,
		TimescaleUp: `
			-- Hypertable (the table is empty here, so existing indexes are fine)
			SELECT create_hypertable('logs', 'timestamp', if_not_exists => TRUE);

			-- Add retention policy (keep logs for 30 days)
			SELECT add_retention_policy('logs', INTERVAL '30 days', if_not_exists => TRUE);

			-- Add compression policy (compress data older than 7 days)
			ALTER TABLE logs SET (
				timescaledb.compress,
				timescaledb.compress_segmentby = 'level'
			);
			SELECT add_compression_policy('logs', INTERVAL '7 days', if_not_exists => TRUE);
		`,
		Down: `
			DROP TABLE IF EXISTS logs;
		`,
	},
	{
		Version:     6,
		Description: "Create proxy_requests table as hypertable",
		Up: `
			CREATE TABLE IF NOT EXISTS proxy_requests (
				id BIGSERIAL,
				timestamp TIMESTAMP NOT NULL DEFAULT NOW(),
				proxy_id INTEGER REFERENCES proxies(id) ON DELETE CASCADE,
				proxy_address VARCHAR(255) NOT NULL,
				method VARCHAR(10) NOT NULL,
				url TEXT,
				status_code INTEGER,
				response_time INTEGER,
				success BOOLEAN NOT NULL,
				error TEXT
			);

			-- Create indexes
			CREATE INDEX idx_proxy_requests_proxy_id ON proxy_requests(proxy_id, timestamp DESC);
			CREATE INDEX idx_proxy_requests_success ON proxy_requests(success, timestamp DESC);
			CREATE INDEX idx_proxy_requests_timestamp ON proxy_requests(timestamp DESC);
		`,
		TimescaleUp: `
			-- Hypertable (the table is empty here, so existing indexes are fine)
			SELECT create_hypertable('proxy_requests', 'timestamp', if_not_exists => TRUE);

			-- Add retention policy (keep request logs for 90 days)
			SELECT add_retention_policy('proxy_requests', INTERVAL '90 days', if_not_exists => TRUE);

			-- Add compression policy (compress data older than 14 days)
			ALTER TABLE proxy_requests SET (
				timescaledb.compress,
				timescaledb.compress_segmentby = 'proxy_id'
			);
			SELECT add_compression_policy('proxy_requests', INTERVAL '14 days', if_not_exists => TRUE);
		`,
		Down: `
			DROP TABLE IF EXISTS proxy_requests;
		`,
	},
	{
		Version:     7,
		Description: "Add log retention settings",
		Up: `
			INSERT INTO settings (key, value) VALUES
			('log_retention', '{"enabled": true, "retention_days": 30, "compression_after_days": 7, "cleanup_interval_hours": 24}'::jsonb)
			ON CONFLICT (key) DO NOTHING;
		`,
		Down: `
			DELETE FROM settings WHERE key = 'log_retention';
		`,
	},
	{
		Version:     8,
		Description: "Add metadata source index for proxy logs filtering",
		Up: `
			CREATE INDEX IF NOT EXISTS idx_logs_metadata_source ON logs((metadata->>'source'));
		`,
		Down: `
			DROP INDEX IF EXISTS idx_logs_metadata_source;
		`,
	},
	{
		Version:     9,
		Description: "Add unique constraint to proxy address",
		Up: `
			-- First, remove any duplicate proxies (keep the oldest one)
			DELETE FROM proxies
			WHERE id NOT IN (
				SELECT MIN(id)
				FROM proxies
				GROUP BY address, protocol
			);

			-- Now add the unique constraint
			ALTER TABLE proxies ADD CONSTRAINT unique_proxy_address_protocol UNIQUE (address, protocol);
		`,
		Down: `
			ALTER TABLE proxies DROP CONSTRAINT IF EXISTS unique_proxy_address_protocol;
		`,
	},
	{
		Version:     11,
		Description: "Add GeoIP fields to proxies table",
		Up: `
			ALTER TABLE proxies
				ADD COLUMN IF NOT EXISTS country_code  VARCHAR(3),
				ADD COLUMN IF NOT EXISTS country_name  VARCHAR(100),
				ADD COLUMN IF NOT EXISTS region_name   VARCHAR(100),
				ADD COLUMN IF NOT EXISTS city_name     VARCHAR(100),
				ADD COLUMN IF NOT EXISTS latitude      DOUBLE PRECISION,
				ADD COLUMN IF NOT EXISTS longitude     DOUBLE PRECISION,
				ADD COLUMN IF NOT EXISTS isp           VARCHAR(255),
				ADD COLUMN IF NOT EXISTS geo_updated_at TIMESTAMP;

			CREATE INDEX IF NOT EXISTS idx_proxies_country_code ON proxies(country_code);
			CREATE INDEX IF NOT EXISTS idx_proxies_region_name  ON proxies(region_name);
		`,
		Down: `
			ALTER TABLE proxies
				DROP COLUMN IF EXISTS country_code,
				DROP COLUMN IF EXISTS country_name,
				DROP COLUMN IF EXISTS region_name,
				DROP COLUMN IF EXISTS city_name,
				DROP COLUMN IF EXISTS latitude,
				DROP COLUMN IF EXISTS longitude,
				DROP COLUMN IF EXISTS isp,
				DROP COLUMN IF EXISTS geo_updated_at;
			DROP INDEX IF EXISTS idx_proxies_country_code;
			DROP INDEX IF EXISTS idx_proxies_region_name;
		`,
	},
	{
		Version:     12,
		Description: "Create proxy_sources table",
		Up: `
			CREATE TABLE IF NOT EXISTS proxy_sources (
				id          SERIAL PRIMARY KEY,
				name        VARCHAR(255) NOT NULL,
				url         TEXT NOT NULL,
				protocol    VARCHAR(20) NOT NULL DEFAULT 'http',
				enabled     BOOLEAN NOT NULL DEFAULT true,
				interval_minutes INTEGER NOT NULL DEFAULT 60,
				last_fetched_at  TIMESTAMP,
				last_count       INTEGER NOT NULL DEFAULT 0,
				last_error       TEXT,
				created_at  TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at  TIMESTAMP NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_proxy_sources_enabled ON proxy_sources(enabled);
		`,
		Down: `
			DROP TABLE IF EXISTS proxy_sources;
		`,
	},
	{
		Version:     13,
		Description: "Create proxy pools and pool_proxies tables",
		Up: `
			CREATE TABLE IF NOT EXISTS proxy_pools (
				id               SERIAL PRIMARY KEY,
				name             VARCHAR(255) NOT NULL,
				description      TEXT,
				country_code     VARCHAR(3),
				region_name      VARCHAR(100),
				city_name        VARCHAR(100),
				rotation_method  VARCHAR(30) NOT NULL DEFAULT 'roundrobin',
				stick_count      INTEGER NOT NULL DEFAULT 10,
				health_check_url TEXT NOT NULL DEFAULT 'https://api.ipify.org',
				health_check_cron VARCHAR(100) NOT NULL DEFAULT '*/30 * * * *',
				health_check_enabled BOOLEAN NOT NULL DEFAULT true,
				auto_sync        BOOLEAN NOT NULL DEFAULT true,
				enabled          BOOLEAN NOT NULL DEFAULT true,
				created_at       TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at       TIMESTAMP NOT NULL DEFAULT NOW()
			);

			CREATE TABLE IF NOT EXISTS pool_proxies (
				pool_id   INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				proxy_id  INTEGER NOT NULL REFERENCES proxies(id) ON DELETE CASCADE,
				added_at  TIMESTAMP NOT NULL DEFAULT NOW(),
				PRIMARY KEY (pool_id, proxy_id)
			);

			CREATE INDEX IF NOT EXISTS idx_pool_proxies_pool_id  ON pool_proxies(pool_id);
			CREATE INDEX IF NOT EXISTS idx_pool_proxies_proxy_id ON pool_proxies(proxy_id);
		`,
		Down: `
			DROP TABLE IF EXISTS pool_proxies;
			DROP TABLE IF EXISTS proxy_pools;
		`,
	},
	{
		Version:     16,
		Description: "Create admin_credentials table for dashboard authentication",
		Up: `
			CREATE TABLE IF NOT EXISTS admin_credentials (
				id            SERIAL PRIMARY KEY,
				username      VARCHAR(255) NOT NULL UNIQUE,
				password_hash TEXT NOT NULL,
				created_at    TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at    TIMESTAMP NOT NULL DEFAULT NOW()
			);
		`,
		Down: `DROP TABLE IF EXISTS admin_credentials;`,
	},
	{
		Version:     15,
		Description: "Add pool_geo_filters table for multi-location pool membership",
		Up: `
			CREATE TABLE IF NOT EXISTS pool_geo_filters (
				id           SERIAL PRIMARY KEY,
				pool_id      INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				country_code VARCHAR(3),
				city_name    VARCHAR(100),
				UNIQUE (pool_id, country_code, city_name)
			);
			CREATE INDEX IF NOT EXISTS idx_pool_geo_filters_pool_id ON pool_geo_filters(pool_id);

			-- Migrate existing single country/city filters into the new table
			INSERT INTO pool_geo_filters (pool_id, country_code, city_name)
			SELECT id, country_code, city_name
			FROM proxy_pools
			WHERE country_code IS NOT NULL
			ON CONFLICT DO NOTHING;
		`,
		Down: `DROP TABLE IF EXISTS pool_geo_filters;`,
	},
	{
		Version:     14,
		Description: "Create proxy_users table for per-user pool authentication",
		Up: `
			CREATE TABLE IF NOT EXISTS proxy_users (
				id               SERIAL PRIMARY KEY,
				username         VARCHAR(255) NOT NULL UNIQUE,
				password_hash    TEXT NOT NULL,
				enabled          BOOLEAN NOT NULL DEFAULT true,
				main_pool_id     INTEGER REFERENCES proxy_pools(id) ON DELETE SET NULL,
				fallback_pool_ids INTEGER[] NOT NULL DEFAULT '{}',
				max_retries      INTEGER NOT NULL DEFAULT 5,
				created_at       TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at       TIMESTAMP NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_proxy_users_username ON proxy_users(username);
			CREATE INDEX IF NOT EXISTS idx_proxy_users_enabled  ON proxy_users(enabled);
		`,
		Down: `
			DROP TABLE IF EXISTS proxy_users;
		`,
	},
	{
		Version:     17,
		Description: "Add tags to proxies table",
		Up: `
			ALTER TABLE proxies ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}';
			CREATE INDEX IF NOT EXISTS idx_proxies_tags ON proxies USING gin(tags);
		`,
		Down: `
			DROP INDEX IF EXISTS idx_proxies_tags;
			ALTER TABLE proxies DROP COLUMN IF EXISTS tags;
		`,
	},
	{
		Version:     18,
		Description: "Add sync_mode to proxy_pools, ISP filter table, pool_alerts table",
		Up: `
			-- sync_mode: 'auto' | 'manual'
			ALTER TABLE proxy_pools ADD COLUMN IF NOT EXISTS sync_mode VARCHAR(10) NOT NULL DEFAULT 'auto';

			-- ISP filters for pools
			CREATE TABLE IF NOT EXISTS pool_isp_filters (
				id       SERIAL PRIMARY KEY,
				pool_id  INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				isp      TEXT NOT NULL,
				UNIQUE (pool_id, isp)
			);
			CREATE INDEX IF NOT EXISTS idx_pool_isp_filters_pool_id ON pool_isp_filters(pool_id);

			-- Tag filters for pools
			CREATE TABLE IF NOT EXISTS pool_tag_filters (
				id      SERIAL PRIMARY KEY,
				pool_id INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				tag     TEXT NOT NULL,
				UNIQUE (pool_id, tag)
			);
			CREATE INDEX IF NOT EXISTS idx_pool_tag_filters_pool_id ON pool_tag_filters(pool_id);

			-- Alert rules per pool: fire webhook when active proxy count drops below threshold
			CREATE TABLE IF NOT EXISTS pool_alert_rules (
				id                  SERIAL PRIMARY KEY,
				pool_id             INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				enabled             BOOLEAN NOT NULL DEFAULT true,
				min_active_proxies  INTEGER NOT NULL DEFAULT 5,
				webhook_url         TEXT NOT NULL,
				webhook_method      VARCHAR(10) NOT NULL DEFAULT 'POST',
				last_fired_at       TIMESTAMP,
				cooldown_minutes    INTEGER NOT NULL DEFAULT 30,
				created_at          TIMESTAMP NOT NULL DEFAULT NOW(),
				updated_at          TIMESTAMP NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_pool_alert_rules_pool_id ON pool_alert_rules(pool_id);
		`,
		Down: `
			DROP TABLE IF EXISTS pool_alert_rules;
			DROP TABLE IF EXISTS pool_tag_filters;
			DROP TABLE IF EXISTS pool_isp_filters;
			ALTER TABLE proxy_pools DROP COLUMN IF EXISTS sync_mode;
		`,
	},
	{
		Version:     20,
		Description: "Add source_id to proxies for cascade delete on source removal",
		Up: `
			ALTER TABLE proxies ADD COLUMN IF NOT EXISTS source_id INTEGER REFERENCES proxy_sources(id) ON DELETE CASCADE;
			CREATE INDEX IF NOT EXISTS idx_proxies_source_id ON proxies(source_id);
		`,
		Down: `
			DROP INDEX IF EXISTS idx_proxies_source_id;
			ALTER TABLE proxies DROP COLUMN IF EXISTS source_id;
		`,
	},
	{
		Version:     19,
		Description: "Add proxy cleanup settings and rate limit to proxy_users",
		Up: `
			-- Dead proxy cleanup settings
			INSERT INTO settings (key, value) VALUES
			('proxy_cleanup', '{"enabled": false, "max_failed_days": 7, "min_success_rate": 0, "cleanup_interval_hours": 24}'::jsonb)
			ON CONFLICT (key) DO NOTHING;

			-- Per-user rate limiting
			ALTER TABLE proxy_users ADD COLUMN IF NOT EXISTS requests_per_minute INTEGER NOT NULL DEFAULT 0;
		`,
		Down: `
			DELETE FROM settings WHERE key = 'proxy_cleanup';
			ALTER TABLE proxy_users DROP COLUMN IF EXISTS requests_per_minute;
		`,
	},
	{
		Version:     10,
		Description: "Update default timeout and retry settings for better proxy compatibility",
		Up: `
			-- Update rotation settings: increase timeout from 30s to 90s, retries from 2 to 3
			UPDATE settings
			SET value = jsonb_set(
				jsonb_set(value, '{timeout}', '90'),
				'{retries}', '3'
			)
			WHERE key = 'rotation';

			-- Update healthcheck settings: increase timeout from 30s to 60s
			UPDATE settings
			SET value = jsonb_set(value, '{timeout}', '60')
			WHERE key = 'healthcheck';
		`,
		Down: `
			-- Revert rotation settings to original values
			UPDATE settings
			SET value = jsonb_set(
				jsonb_set(value, '{timeout}', '30'),
				'{retries}', '2'
			)
			WHERE key = 'rotation';

			-- Revert healthcheck settings to original values
			UPDATE settings
			SET value = jsonb_set(value, '{timeout}', '30')
			WHERE key = 'healthcheck';
		`,
	},
	{
		Version:     21,
		Description: "Source: last_total column + per-source soft cleanup settings + proxies.last_seen_at",
		Up: `
			-- proxy_sources: total lines in last fetch + opt-in cleanup config
			ALTER TABLE proxy_sources
			  ADD COLUMN IF NOT EXISTS last_total       INTEGER NOT NULL DEFAULT 0,
			  ADD COLUMN IF NOT EXISTS cleanup_enabled  BOOLEAN NOT NULL DEFAULT false,
			  ADD COLUMN IF NOT EXISTS cleanup_days     INTEGER NOT NULL DEFAULT 7;

			-- proxies: last time a proxy was seen in its source's fetch response
			ALTER TABLE proxies
			  ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMP;

			CREATE INDEX IF NOT EXISTS idx_proxies_source_last_seen
			  ON proxies(source_id, last_seen_at)
			  WHERE source_id IS NOT NULL;
		`,
		Down: `
			DROP INDEX IF EXISTS idx_proxies_source_last_seen;
			ALTER TABLE proxies       DROP COLUMN IF EXISTS last_seen_at;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS cleanup_days;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS cleanup_enabled;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS last_total;
		`,
	},
	{
		Version:     22,
		Description: "Add default geoip settings",
		Up: `
			INSERT INTO settings (key, value) VALUES
			('geoip', '{"provider": "ip-api", "maxmind_license_key": "", "maxmind_db_path": "data/GeoLite2-City.mmdb", "maxmind_url": "https://raw.githubusercontent.com/P3TERX/GeoLite.mmdb/download/GeoLite2-City.mmdb", "auto_update": false, "update_interval_hours": 168}'::jsonb)
			ON CONFLICT (key) DO NOTHING;
		`,
		Down: `
			DELETE FROM settings WHERE key = 'geoip';
		`,
	},
	{
		Version:     23,
		Description: "Add allow_working_proxies_export to proxy_users table",
		Up: `
			ALTER TABLE proxy_users
				ADD COLUMN IF NOT EXISTS allow_working_proxies_export BOOLEAN NOT NULL DEFAULT false;
		`,
		Down: `
			ALTER TABLE proxy_users
				DROP COLUMN IF EXISTS allow_working_proxies_export;
		`,
	},
	{
		Version:     24,
		Description: "Add strict_tls setting to healthcheck (default false for backward compatibility)",
		Up: `
			UPDATE settings
			SET value = jsonb_set(value, '{strict_tls}', 'false', true)
			WHERE key = 'healthcheck';
		`,
		Down: `
			UPDATE settings
			SET value = value - 'strict_tls'
			WHERE key = 'healthcheck';
		`,
	},
	{
		Version:     25,
		Description: "Create system_secrets table so the JWT signing key survives restarts",
		Up: `
			CREATE TABLE IF NOT EXISTS system_secrets (
				key        VARCHAR(64) PRIMARY KEY,
				value      TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL DEFAULT NOW()
			);
		`,
		Down: `DROP TABLE IF EXISTS system_secrets;`,
	},
	{
		Version:     26,
		Description: "Partial index for the geo enrichment backlog (un-geotagged proxies)",
		Up: `
			CREATE INDEX IF NOT EXISTS idx_proxies_geo_backlog
				ON proxies (address)
				WHERE country_code IS NULL AND geo_updated_at IS NULL;
		`,
		Down: `DROP INDEX IF EXISTS idx_proxies_geo_backlog;`,
	},
	{
		Version:     27,
		Description: "Provider-backed proxy sources (provider id + JSON config)",
		Up: `
			ALTER TABLE proxy_sources ADD COLUMN IF NOT EXISTS provider VARCHAR(32);
			ALTER TABLE proxy_sources ADD COLUMN IF NOT EXISTS provider_config JSONB;
		`,
		Down: `
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS provider_config;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS provider;
		`,
	},
	{
		Version:     28,
		Description: "Pool default residential target (country, city, sticky minutes)",
		Up:          `ALTER TABLE proxy_pools ADD COLUMN IF NOT EXISTS default_target JSONB;`,
		Down:        `ALTER TABLE proxy_pools DROP COLUMN IF EXISTS default_target;`,
	},
	{
		Version:     29,
		Description: "Provider balance meters on proxy sources",
		Up: `
			ALTER TABLE proxy_sources ADD COLUMN IF NOT EXISTS balance JSONB;
			ALTER TABLE proxy_sources ADD COLUMN IF NOT EXISTS balance_checked_at TIMESTAMPTZ;
			ALTER TABLE proxy_sources ADD COLUMN IF NOT EXISTS balance_error TEXT;
		`,
		Down: `
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS balance_error;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS balance_checked_at;
			ALTER TABLE proxy_sources DROP COLUMN IF EXISTS balance;
		`,
	},
	{
		Version:     30,
		Description: "Low-balance alert rules per source meter",
		Up: `
			CREATE TABLE IF NOT EXISTS source_alert_rules (
				id               SERIAL PRIMARY KEY,
				source_id        INTEGER NOT NULL REFERENCES proxy_sources(id) ON DELETE CASCADE,
				meter_key        VARCHAR(64) NOT NULL,
				below            BIGINT NOT NULL,
				enabled          BOOLEAN NOT NULL DEFAULT true,
				webhook_url      TEXT NOT NULL,
				webhook_method   VARCHAR(10) NOT NULL DEFAULT 'POST',
				cooldown_minutes INTEGER NOT NULL DEFAULT 60,
				last_fired_at    TIMESTAMPTZ,
				created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				UNIQUE (source_id, meter_key)
			);
		`,
		Down: `DROP TABLE IF EXISTS source_alert_rules;`,
	},
	{
		Version:     31,
		Description: "Add allow_mcp to proxy_users",
		Up: `
			ALTER TABLE proxy_users ADD COLUMN IF NOT EXISTS allow_mcp BOOLEAN NOT NULL DEFAULT false;
		`,
		Down: `
			ALTER TABLE proxy_users DROP COLUMN IF EXISTS allow_mcp;
		`,
	},
	{
		Version:     32,
		Description: "Protocol filters for pools (cross-cutting restriction on proxy protocol)",
		Up: `
			CREATE TABLE IF NOT EXISTS pool_protocol_filters (
				id       SERIAL PRIMARY KEY,
				pool_id  INTEGER NOT NULL REFERENCES proxy_pools(id) ON DELETE CASCADE,
				protocol VARCHAR(10) NOT NULL,
				UNIQUE (pool_id, protocol)
			);
			CREATE INDEX IF NOT EXISTS idx_pool_protocol_filters_pool_id ON pool_protocol_filters(pool_id);
		`,
		Down: `
			DROP TABLE IF EXISTS pool_protocol_filters;
		`,
	},
	{
		// Auto-removal counts the days since a proxy failed; last_check can't
		// say, since every check renews it. Proxies failed before this
		// migration start counting now. A trigger, because several statements
		// write the status.
		Version:     33,
		Description: "Track when a proxy was marked failed",
		Up: `
			ALTER TABLE proxies ADD COLUMN IF NOT EXISTS failed_since TIMESTAMP;
			UPDATE proxies SET failed_since = NOW() WHERE status = 'failed';
			CREATE OR REPLACE FUNCTION set_proxy_failed_since() RETURNS trigger AS $$
			BEGIN
				NEW.failed_since := CASE WHEN NEW.status = 'failed' THEN COALESCE(OLD.failed_since, NOW()) END;
				RETURN NEW;
			END
			$$ LANGUAGE plpgsql;
			DROP TRIGGER IF EXISTS proxies_failed_since ON proxies;
			CREATE TRIGGER proxies_failed_since BEFORE UPDATE OF status ON proxies
				FOR EACH ROW EXECUTE FUNCTION set_proxy_failed_since();
		`,
		Down: `
			DROP TRIGGER IF EXISTS proxies_failed_since ON proxies;
			DROP FUNCTION IF EXISTS set_proxy_failed_since();
			ALTER TABLE proxies DROP COLUMN IF EXISTS failed_since;
		`,
	},
}

// Migrate runs all pending migrations
func (db *DB) Migrate(ctx context.Context) error {
	db.logger.Info("starting database migrations")

	if err := db.DetectTimescale(ctx); err != nil {
		return err
	}

	// Sort migrations by version
	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})

	// Load the set of already-applied versions. We track each version
	// individually instead of using MAX(version) as a watermark: the migration
	// slice is intentionally NOT strictly ascending (e.g. 15 after 16, 10 after
	// 20), so a lower-numbered migration added in a later release must still run
	// rather than being silently skipped because it sits below the highest
	// applied version.
	applied, err := db.getAppliedVersions(ctx)
	if err != nil {
		return fmt.Errorf("failed to get applied migrations: %w", err)
	}

	db.logger.Info("current database version", "version", maxAppliedVersion(applied))

	// Apply pending migrations
	appliedCount := 0
	for _, migration := range migrations {
		if applied[migration.Version] {
			continue
		}

		db.logger.Info("applying migration",
			"version", migration.Version,
			"description", migration.Description,
		)

		if err := db.applyMigration(ctx, migration); err != nil {
			return fmt.Errorf("failed to apply migration %d: %w", migration.Version, err)
		}

		appliedCount++
	}

	if appliedCount == 0 {
		db.logger.Info("no migrations to apply")
	} else {
		db.logger.Info("migrations completed", "applied", appliedCount)
	}

	return nil
}

// DetectTimescale records whether TimescaleDB can actually be used: the
// extension must be available, enable cleanly (managed hosts may list it
// without allowing it), and run under the community license (the Apache
// edition has no retention/compression policies). Otherwise Rota runs on
// plain PostgreSQL.
func (db *DB) DetectTimescale(ctx context.Context) error {
	db.hasTimescale = false
	var available bool
	if err := db.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb')`,
	).Scan(&available); err != nil {
		return fmt.Errorf("detect timescaledb: %w", err)
	}
	if !available {
		db.logger.Info("timescaledb not available — running on plain PostgreSQL")
		return nil
	}
	if _, err := db.Pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS timescaledb`); err != nil {
		db.logger.Warn("timescaledb is listed but cannot be enabled — running on plain PostgreSQL", "error", err)
		return nil
	}
	var license string
	if err := db.Pool.QueryRow(ctx,
		`SELECT COALESCE(current_setting('timescaledb.license', true), '')`,
	).Scan(&license); err != nil {
		return fmt.Errorf("detect timescaledb license: %w", err)
	}
	if license == "apache" {
		db.logger.Warn("timescaledb runs under the apache license (no retention/compression policies) — running on plain PostgreSQL")
		return nil
	}
	db.hasTimescale = true
	return nil
}

// getCurrentVersion returns the current migration version
func (db *DB) getCurrentVersion(ctx context.Context) (int, error) {
	// Check if migrations table exists
	var exists bool
	query := `
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_schema = current_schema()
			AND table_name = 'schema_migrations'
		);
	`
	if err := db.Pool.QueryRow(ctx, query).Scan(&exists); err != nil {
		return 0, err
	}

	if !exists {
		return 0, nil
	}

	// Get latest version
	var version int
	query = `SELECT COALESCE(MAX(version), 0) FROM schema_migrations;`
	if err := db.Pool.QueryRow(ctx, query).Scan(&version); err != nil {
		return 0, err
	}

	return version, nil
}

// getAppliedVersions returns the set of migration versions already recorded in
// schema_migrations. Reading every recorded version (rather than just the
// MAX) lets Migrate detect and run out-of-order or later-added migrations
// whose version number is below the current watermark.
func (db *DB) getAppliedVersions(ctx context.Context) (map[int]bool, error) {
	applied := make(map[int]bool)

	// Check if migrations table exists
	var exists bool
	query := `
		SELECT EXISTS (
			SELECT FROM information_schema.tables
			WHERE table_schema = current_schema()
			AND table_name = 'schema_migrations'
		);
	`
	if err := db.Pool.QueryRow(ctx, query).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		// Fresh DB — nothing applied yet.
		return applied, nil
	}

	rows, err := db.Pool.Query(ctx, `SELECT version FROM schema_migrations;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

// maxAppliedVersion returns the highest version in the applied set (0 if empty).
func maxAppliedVersion(applied map[int]bool) int {
	max := 0
	for v := range applied {
		if v > max {
			max = v
		}
	}
	return max
}

// applyMigration applies a single migration
func (db *DB) applyMigration(ctx context.Context, migration Migration) error {
	return pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		// Execute migration
		if _, err := tx.Exec(ctx, migration.Up); err != nil {
			return fmt.Errorf("failed to execute migration: %w", err)
		}
		if db.hasTimescale && migration.TimescaleUp != "" {
			if _, err := tx.Exec(ctx, migration.TimescaleUp); err != nil {
				return fmt.Errorf("failed to execute timescale migration: %w", err)
			}
		}

		// Record migration
		query := `
			INSERT INTO schema_migrations (version, description, applied_at)
			VALUES ($1, $2, $3)
		`
		if _, err := tx.Exec(ctx, query, migration.Version, migration.Description, time.Now()); err != nil {
			return fmt.Errorf("failed to record migration: %w", err)
		}

		return nil
	})
}

// Rollback rolls back the last migration
func (db *DB) Rollback(ctx context.Context) error {
	db.logger.Info("rolling back last migration")

	// Get current version
	currentVersion, err := db.getCurrentVersion(ctx)
	if err != nil {
		return fmt.Errorf("failed to get current version: %w", err)
	}

	if currentVersion == 0 {
		db.logger.Info("no migrations to rollback")
		return nil
	}

	// Find migration to rollback
	var migrationToRollback *Migration
	for i := range migrations {
		if migrations[i].Version == currentVersion {
			migrationToRollback = &migrations[i]
			break
		}
	}

	if migrationToRollback == nil {
		return fmt.Errorf("migration version %d not found", currentVersion)
	}

	db.logger.Info("rolling back migration",
		"version", migrationToRollback.Version,
		"description", migrationToRollback.Description,
	)

	return pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		// Execute rollback
		if _, err := tx.Exec(ctx, migrationToRollback.Down); err != nil {
			return fmt.Errorf("failed to execute rollback: %w", err)
		}

		// Remove migration record
		query := `DELETE FROM schema_migrations WHERE version = $1`
		if _, err := tx.Exec(ctx, query, migrationToRollback.Version); err != nil {
			return fmt.Errorf("failed to remove migration record: %w", err)
		}

		return nil
	})
}

// GetMigrationStatus returns the status of all migrations
func (db *DB) GetMigrationStatus(ctx context.Context) ([]map[string]interface{}, error) {
	applied, err := db.getAppliedVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get applied migrations: %w", err)
	}

	var status []map[string]interface{}
	for _, migration := range migrations {
		status = append(status, map[string]interface{}{
			"version":     migration.Version,
			"description": migration.Description,
			"applied":     applied[migration.Version],
		})
	}

	return status, nil
}
