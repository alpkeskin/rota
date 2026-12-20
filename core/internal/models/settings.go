package models

import "time"

// Settings represents system configuration
type Settings struct {
	Authentication AuthenticationSettings `json:"authentication"`
	Rotation       RotationSettings       `json:"rotation"`
	RateLimit      RateLimitSettings      `json:"rate_limit"`
	HealthCheck    HealthCheckSettings    `json:"healthcheck"`
	LogRetention   LogRetentionSettings   `json:"log_retention"`
	ProxyCleanup   ProxyCleanupSettings   `json:"proxy_cleanup"`
	Quarantine     QuarantineSettings     `json:"quarantine"`
	GeoIP          GeoIPSettings          `json:"geoip"`
}

// AuthenticationSettings represents proxy server authentication configuration
// This controls authentication for incoming requests to the PROXY server (port 8000)
// NOT for dashboard/API login (which uses ROTA_ADMIN_USER/ROTA_ADMIN_PASSWORD)
type AuthenticationSettings struct {
	Enabled  bool   `json:"enabled"`  // Enable authentication for proxy requests
	Username string `json:"username"` // Username for proxy authentication
	Password string `json:"password"` // Password for proxy authentication (write-only)
}

// RotationSettings represents proxy rotation configuration
type RotationSettings struct {
	Method             string            `json:"method"`
	TimeBased          TimeBasedSettings `json:"time_based,omitempty"`
	RemoveUnhealthy    bool              `json:"remove_unhealthy"`
	Fallback           bool              `json:"fallback"`
	FallbackMaxRetries int               `json:"fallback_max_retries"`
	FollowRedirect     bool              `json:"follow_redirect"`
	Timeout            int               `json:"timeout"`
	Retries            int               `json:"retries"`
	AllowedProtocols   []string          `json:"allowed_protocols"` // ["http", "https", "socks4", "socks4a", "socks5"], empty means all
	MaxResponseTime    int               `json:"max_response_time"` // in milliseconds, 0 means no limit
	MinSuccessRate     float64           `json:"min_success_rate"`  // 0-100, 0 means no minimum
}

// TimeBasedSettings represents time-based rotation settings
type TimeBasedSettings struct {
	Interval int `json:"interval"` // in seconds
}

// RateLimitSettings represents rate limiting configuration
type RateLimitSettings struct {
	Enabled     bool `json:"enabled"`
	Interval    int  `json:"interval"` // in seconds
	MaxRequests int  `json:"max_requests"`
}

// HealthCheckSettings represents health check configuration
type HealthCheckSettings struct {
	Timeout   int      `json:"timeout"`
	Workers   int      `json:"workers"`
	URL       string   `json:"url"`
	Status    int      `json:"status"`
	Headers   []string `json:"headers"`
	StrictTLS bool     `json:"strict_tls"` // Enable real TLS certificate validation during health checks
}

// QuarantineSettings represents the proxy quarantine (circuit breaker)
// configuration. A proxy that accumulates TriggerThreshold consecutive
// proxy-side failures in live traffic is moved to 'quarantined' (out of
// rotation). A background monitor re-checks quarantined proxies every
// RecheckIntervalSeconds: RecoverSuccesses consecutive successes return the
// proxy to 'active', EscalateFailures consecutive failures escalate it to
// 'failed'. FailureStatusCodes are always counted as proxy-side failures;
// SignatureStatusCodes only count when the response Server header carries one
// of ServerSignatures (so a site's own 403/500 doesn't blame the proxy).
type QuarantineSettings struct {
	Enabled                bool     `json:"enabled"`
	TriggerThreshold       int      `json:"trigger_threshold"`
	RecheckIntervalSeconds int      `json:"recheck_interval_seconds"`
	RecoverSuccesses       int      `json:"recover_successes"`
	EscalateFailures       int      `json:"escalate_failures"`
	FailureStatusCodes     []int    `json:"failure_status_codes"`
	SignatureStatusCodes   []int    `json:"signature_status_codes"`
	ServerSignatures       []string `json:"server_signatures"`
}

// LogRetentionSettings represents log retention and cleanup configuration
type LogRetentionSettings struct {
	Enabled              bool `json:"enabled"`                // Enable automatic log cleanup
	RetentionDays        int  `json:"retention_days"`         // Days to keep logs (7, 15, 30, 60, 90)
	CompressionAfterDays int  `json:"compression_after_days"` // Compress logs older than X days (1, 3, 7, 14)
	CleanupIntervalHours int  `json:"cleanup_interval_hours"` // How often to run cleanup (1, 6, 12, 24)
}

// ProxyCleanupSettings represents dead proxy auto-removal configuration
type ProxyCleanupSettings struct {
	Enabled              bool    `json:"enabled"`                // Enable automatic dead proxy cleanup
	MaxFailedDays        int     `json:"max_failed_days"`        // Remove proxies failed for more than N days
	MinSuccessRate       float64 `json:"min_success_rate"`       // Remove proxies with success rate below X% (0 = disabled)
	CleanupIntervalHours int     `json:"cleanup_interval_hours"` // How often to run cleanup
}

// GeoIPSettings represents GeoIP geolocation configuration
type GeoIPSettings struct {
	Provider            string    `json:"provider"`              // "ip-api" or "maxmind"
	MaxMindLicenseKey   string    `json:"maxmind_license_key"`   // MaxMind license key for auto-download
	MaxMindDBPath       string    `json:"maxmind_db_path"`       // Path to local .mmdb file
	MaxMindURL          string    `json:"maxmind_url"`           // Custom download URL (optional)
	AutoUpdate          bool      `json:"auto_update"`           // Enable automatic DB update on interval
	UpdateIntervalHours int       `json:"update_interval_hours"` // How often to update in hours (default 168 = 7 days)
	LastUpdatedAt       time.Time `json:"last_updated_at"`       // Timestamp of last successful update
}

// SettingRecord represents a settings database record
type SettingRecord struct {
	Key       string         `json:"key"`
	Value     map[string]any `json:"value"`
	UpdatedAt time.Time      `json:"updated_at"`
}
