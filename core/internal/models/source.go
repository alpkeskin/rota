package models

import (
	"encoding/json"
	"time"

	"github.com/alpkeskin/rota/core/internal/providers"
)

// ProxySource represents a remote URL that provides a list of proxies
type ProxySource struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Protocol string `json:"protocol"`
	// Provider is empty for a plain URL list, else a registered provider id
	// (see internal/providers). ProviderConfig holds that provider's settings.
	Provider        string          `json:"provider,omitempty"`
	ProviderConfig  json.RawMessage `json:"provider_config,omitempty"`
	Enabled         bool            `json:"enabled"`
	IntervalMinutes int             `json:"interval_minutes"`
	LastFetchedAt   *time.Time      `json:"last_fetched_at,omitempty"`
	LastCount       int             `json:"last_count"` // newly imported on last fetch
	LastTotal       int             `json:"last_total"` // total lines returned on last fetch
	LastError       *string         `json:"last_error,omitempty"`
	CleanupEnabled  bool            `json:"cleanup_enabled"` // per-source opt-in soft cleanup
	CleanupDays     int             `json:"cleanup_days"`    // delete proxies stale for this many days
	// Balance is the provider's last good balance; BalanceError is set when
	// the latest check failed (the old Balance is kept).
	Balance          []providers.Meter `json:"balance,omitempty"`
	BalanceCheckedAt *time.Time        `json:"balance_checked_at,omitempty"`
	BalanceError     *string           `json:"balance_error,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// CreateProxySourceRequest is the payload for creating a source
type CreateProxySourceRequest struct {
	Name            string          `json:"name"     validate:"required"`
	URL             string          `json:"url"      validate:"required_without=Provider,omitempty,url"`
	Protocol        string          `json:"protocol" validate:"required,oneof=http https socks4 socks4a socks5"`
	Provider        string          `json:"provider,omitempty"`
	ProviderConfig  json.RawMessage `json:"provider_config,omitempty"`
	Enabled         bool            `json:"enabled"`
	IntervalMinutes int             `json:"interval_minutes" validate:"min=1"`
	CleanupEnabled  bool            `json:"cleanup_enabled"`
	CleanupDays     int             `json:"cleanup_days" validate:"omitempty,min=1,max=365"`
}

// UpdateProxySourceRequest is the payload for updating a source
type UpdateProxySourceRequest struct {
	Name            string          `json:"name"`
	URL             string          `json:"url"`
	Protocol        string          `json:"protocol" validate:"omitempty,oneof=http https socks4 socks4a socks5"`
	ProviderConfig  json.RawMessage `json:"provider_config,omitempty"` // provider sources only; secrets left empty are kept
	Enabled         *bool           `json:"enabled"`
	IntervalMinutes int             `json:"interval_minutes" validate:"omitempty,min=1"`
	CleanupEnabled  *bool           `json:"cleanup_enabled"`
	CleanupDays     int             `json:"cleanup_days" validate:"omitempty,min=1,max=365"`
}

// SourceAlertRule fires a webhook when a source's balance meter drops below
// Below (same unit as the meter; days left for date meters).
type SourceAlertRule struct {
	ID              int        `json:"id"`
	SourceID        int        `json:"source_id"`
	MeterKey        string     `json:"meter_key"`
	Below           int64      `json:"below"`
	Enabled         bool       `json:"enabled"`
	WebhookURL      string     `json:"webhook_url"`
	WebhookMethod   string     `json:"webhook_method"`
	CooldownMinutes int        `json:"cooldown_minutes"`
	LastFiredAt     *time.Time `json:"last_fired_at,omitempty"`
}

// UpsertSourceAlertRuleRequest creates or replaces the rule for one meter.
type UpsertSourceAlertRuleRequest struct {
	Enabled         bool   `json:"enabled"`
	Below           int64  `json:"below"`
	WebhookURL      string `json:"webhook_url"`
	WebhookMethod   string `json:"webhook_method"`
	CooldownMinutes int    `json:"cooldown_minutes"`
}
