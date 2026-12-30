package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds all application configuration
type Config struct {
	ProxyPort int
	// PublicProxyAddr is the host:port agents use for the proxy port in MCP
	// get_proxy answers (ROTA_PUBLIC_PROXY_ADDR); empty = the MCP request's host.
	PublicProxyAddr string
	APIPort         int
	LogLevel        string
	Database        DatabaseConfig
	AdminUser       string
	AdminPass       string
	// AdminPassGenerated is true when ROTA_ADMIN_PASSWORD was not provided and a
	// random password was generated. The server logs it once on first-boot seed.
	AdminPassGenerated bool

	// JWTSecret, when set, signs dashboard tokens instead of the key persisted
	// in the database — for operators who want to control rotation themselves.
	JWTSecret string

	// CORSAllowedOrigins controls the Access-Control-Allow-Origin values.
	// Defaults to ["*"]. Behind the bundled reverse proxy the dashboard is
	// same-origin, so CORS is irrelevant; set this to lock down direct API access.
	CORSAllowedOrigins []string

	// TrustProxyHeaders controls whether X-Forwarded-For / X-Real-IP are honoured
	// when deriving the client IP for the login rate limiter (AUD-20). Only enable
	// this when the API sits behind a trusted reverse proxy (e.g. the bundled
	// Caddy); when directly exposed, a client can spoof these headers to bypass
	// per-IP login throttling, so it defaults to false and RemoteAddr is used.
	// (TRUST_PROXY_HEADERS, default false)
	TrustProxyHeaders bool

	// Auth brute-force protection
	// Per-IP: after AuthIPMaxAttempts failures within AuthIPWindowMinutes,
	// that IP is blocked for AuthIPBlockMinutes.
	// Global: if total login attempts across all IPs exceed AuthGlobalMaxPerMinute
	// in a 1-minute window, the login endpoint is locked for AuthGlobalLockoutMin.
	AuthIPMaxAttempts      int // failed attempts before IP block       (AUTH_IP_MAX_ATTEMPTS, default 10)
	AuthIPWindowMinutes    int // sliding window to count attempts      (AUTH_IP_WINDOW_MINUTES, default 10)
	AuthIPBlockMinutes     int // how long to block an IP               (AUTH_IP_BLOCK_MINUTES, default 30)
	AuthGlobalMaxPerMinute int // max total attempts/min before lockout (AUTH_GLOBAL_MAX_PER_MINUTE, default 1000)
	AuthGlobalLockoutMin   int // global lockout duration in minutes    (AUTH_GLOBAL_LOCKOUT_MINUTES, default 1)

	GeoIP GeoIPConfig
}

// GeoIPConfig controls the GeoIP batch enrichment pipeline (ip-api.com).
type GeoIPConfig struct {
	// BatchRequestsPerMinute is the sliding-window cap on outbound batch
	// requests: at most N in any 60-second window. The ip-api.com free tier
	// allows 15 requests/minute, so the default sits exactly at the limit.
	BatchRequestsPerMinute int // (GEOIP_BATCH_REQUESTS_PER_MINUTE, default 15, range 1-15)
	// BatchSize is the maximum number of IPs per batch request (ip-api.com
	// accepts at most 100 per call).
	BatchSize int // (GEOIP_BATCH_SIZE, default 100, range 1-100)
	// MaxRetries is how many times a retryable batch failure (network error,
	// 429, 5xx) is retried with exponential backoff + jitter.
	MaxRetries int // (GEOIP_MAX_RETRIES, default 3, range 0-10)
	// LocalBatchSize is the number of addresses the geo worker processes per
	// tick when using the local MaxMind DB. Local lookups are fast and not
	// subject to the external rate limit, so this is larger than BatchSize.
	LocalBatchSize int // (GEOIP_LOCAL_BATCH_SIZE, default 1000, range 1-10000)
}

// DatabaseConfig holds database configuration
type DatabaseConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
	SSLMode  string
}

// DSN returns the database connection string
func (d *DatabaseConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		quoteDSN(d.Host), d.Port, quoteDSN(d.User), quoteDSN(d.Password), quoteDSN(d.Name), quoteDSN(d.SSLMode),
	)
}

// quoteDSN quotes a keyword/value connection string value the way libpq reads it.
func quoteDSN(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// Load reads configuration from environment variables. A `.env` file in the
// working directory is read first for standalone (non-Docker) runs; real
// environment variables always win over it.
func Load() (*Config, error) {
	loadDotEnv(".env")

	// When no admin password is supplied, generate a strong random one instead
	// of falling back to a well-known default. It's logged once on first boot.
	adminPass := os.Getenv("ROTA_ADMIN_PASSWORD")
	adminPassGenerated := false
	if adminPass == "" {
		adminPass = generateRandomSecret(12)
		adminPassGenerated = true
	}

	cfg := &Config{
		ProxyPort:       getEnvAsInt("PROXY_PORT", 8000),
		PublicProxyAddr: os.Getenv("ROTA_PUBLIC_PROXY_ADDR"),
		APIPort:         getEnvAsInt("API_PORT", 8001),
		LogLevel:        getEnv("LOG_LEVEL", "info"),
		Database: DatabaseConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvAsInt("DB_PORT", 5432),
			User:     getEnv("DB_USER", "rota"),
			Password: getEnv("DB_PASSWORD", "rota_password"),
			Name:     getEnv("DB_NAME", "rota"),
			SSLMode:  getEnv("DB_SSLMODE", "disable"),
		},
		AdminUser:          getEnv("ROTA_ADMIN_USER", "admin"),
		AdminPass:          adminPass,
		AdminPassGenerated: adminPassGenerated,
		JWTSecret:          os.Getenv("JWT_SECRET"),
		CORSAllowedOrigins: splitAndTrim(getEnv("CORS_ALLOWED_ORIGINS", "*")),

		TrustProxyHeaders: getEnvAsBool("TRUST_PROXY_HEADERS", false),

		AuthIPMaxAttempts:      getEnvAsInt("AUTH_IP_MAX_ATTEMPTS", 10),
		AuthIPWindowMinutes:    getEnvAsInt("AUTH_IP_WINDOW_MINUTES", 10),
		AuthIPBlockMinutes:     getEnvAsInt("AUTH_IP_BLOCK_MINUTES", 30),
		AuthGlobalMaxPerMinute: getEnvAsInt("AUTH_GLOBAL_MAX_PER_MINUTE", 1000),
		AuthGlobalLockoutMin:   getEnvAsInt("AUTH_GLOBAL_LOCKOUT_MINUTES", 1),

		GeoIP: GeoIPConfig{
			BatchRequestsPerMinute: getEnvAsInt("GEOIP_BATCH_REQUESTS_PER_MINUTE", 15),
			BatchSize:              getEnvAsInt("GEOIP_BATCH_SIZE", 100),
			MaxRetries:             getEnvAsInt("GEOIP_MAX_RETRIES", 3),
			LocalBatchSize:         getEnvAsInt("GEOIP_LOCAL_BATCH_SIZE", 1000),
		},
	}

	// Warn (but don't fail) when the well-known default DB password is in use.
	if cfg.Database.Password == "rota_password" {
		fmt.Fprintln(os.Stderr, "config: WARNING using the default DB_PASSWORD; set DB_PASSWORD to a strong value for production")
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return cfg, nil
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.ProxyPort < 1 || c.ProxyPort > 65535 {
		return fmt.Errorf("invalid proxy port: %d", c.ProxyPort)
	}
	if c.APIPort < 1 || c.APIPort > 65535 {
		return fmt.Errorf("invalid API port: %d", c.APIPort)
	}
	if c.ProxyPort == c.APIPort {
		return fmt.Errorf("proxy port and API port cannot be the same: %d", c.ProxyPort)
	}

	validLogLevels := map[string]bool{
		"debug": true,
		"info":  true,
		"warn":  true,
		"error": true,
	}
	if !validLogLevels[c.LogLevel] {
		return fmt.Errorf("invalid log level: %s (must be debug, info, warn, or error)", c.LogLevel)
	}

	if c.GeoIP.BatchRequestsPerMinute < 1 || c.GeoIP.BatchRequestsPerMinute > 15 {
		return fmt.Errorf("invalid GEOIP_BATCH_REQUESTS_PER_MINUTE: %d (must be 1-15; the ip-api.com free tier allows 15/min)", c.GeoIP.BatchRequestsPerMinute)
	}
	if c.GeoIP.BatchSize < 1 || c.GeoIP.BatchSize > 100 {
		return fmt.Errorf("invalid GEOIP_BATCH_SIZE: %d (must be 1-100; ip-api.com accepts at most 100 IPs per batch)", c.GeoIP.BatchSize)
	}
	if c.GeoIP.MaxRetries < 0 || c.GeoIP.MaxRetries > 10 {
		return fmt.Errorf("invalid GEOIP_MAX_RETRIES: %d (must be 0-10)", c.GeoIP.MaxRetries)
	}
	if c.GeoIP.LocalBatchSize < 1 || c.GeoIP.LocalBatchSize > 10000 {
		return fmt.Errorf("invalid GEOIP_LOCAL_BATCH_SIZE: %d (must be 1-10000; per-tick drain for the local MaxMind DB)", c.GeoIP.LocalBatchSize)
	}

	return nil
}

// getEnv retrieves an environment variable or returns a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvAsInt retrieves an environment variable as an integer or returns a
// default value. Parse errors and negative values (all callers here require a
// non-negative int) are rejected with a warning instead of being silently
// swallowed, so a typo can't quietly produce a garbage or negative setting.
func getEnvAsInt(key string, defaultValue int) int {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	intValue, err := strconv.Atoi(value)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: WARNING invalid integer for %s=%q (%v); using default %d\n", key, value, err, defaultValue)
		return defaultValue
	}
	if intValue < 0 {
		fmt.Fprintf(os.Stderr, "config: WARNING negative value for %s=%d not allowed; using default %d\n", key, intValue, defaultValue)
		return defaultValue
	}
	return intValue
}

// getEnvAsBool retrieves an environment variable as a bool or returns a default.
// Accepts 1/t/true/yes/on (case-insensitive) as true; anything else warns and
// falls back to the default.
func getEnvAsBool(key string, defaultValue bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue
	}
	switch strings.ToLower(value) {
	case "1", "t", "true", "yes", "on":
		return true
	case "0", "f", "false", "no", "off":
		return false
	default:
		fmt.Fprintf(os.Stderr, "config: WARNING invalid bool for %s=%q; using default %v\n", key, value, defaultValue)
		return defaultValue
	}
}

// splitAndTrim splits a comma-separated env value into a trimmed, non-empty slice.
func splitAndTrim(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"*"}
	}
	return out
}

// generateRandomSecret returns a hex-encoded cryptographically random string of
// nBytes bytes (2*nBytes characters). Falls back to a static value only if the
// system RNG fails, which should never happen in practice.
func generateRandomSecret(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		fmt.Fprintf(os.Stderr, "config: WARNING system RNG failed (%v); falling back to an INSECURE default secret — set the relevant credential env var explicitly!\n", err)
		return "change-me-please"
	}
	return hex.EncodeToString(b)
}

// loadDotEnv sets KEY=VALUE pairs from path into the process environment for
// keys that are not already set. Missing file, comments and blank lines are
// ignored; surrounding single or double quotes on the value are stripped.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if key == "" || os.Getenv(key) != "" {
			continue
		}
		os.Setenv(key, value)
	}
}
