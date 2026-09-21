// API Response Types

export interface Proxy {
  id: number
  address: string
  protocol: "http" | "https" | "socks4" | "socks4a" | "socks5"
  status: "active" | "failed" | "idle"
  requests: number
  success_rate: number
  avg_response_time: number
  last_check: string
  username?: string
  tags: string[]
  created_at: string
  updated_at: string
  // GeoIP fields (populated by enrichment)
  country_code?: string
  country_name?: string
  region_name?: string
  city_name?: string
  isp?: string
}

export interface ProxiesResponse {
  proxies: Proxy[]
  pagination: {
    page: number
    limit: number
    total: number
    total_pages: number
  }
}

export interface DashboardStats {
  active_proxies: number
  total_proxies: number
  total_requests: number
  avg_success_rate: number
  avg_response_time: number
  request_growth: number
  success_rate_growth: number
  response_time_delta: number
}

export interface ChartDataPoint {
  time: string
  value?: number
  success?: number
  failure?: number
}

export interface ChartResponse {
  data: ChartDataPoint[]
}

export interface LogEntry {
  id: string
  timestamp: string
  level: "info" | "warning" | "error" | "success"
  message: string
  details?: string
  metadata?: Record<string, unknown>
}

export interface LogsResponse {
  logs: LogEntry[]
  pagination: {
    page: number
    limit: number
    total: number
    total_pages: number
  }
}

export interface SystemMetrics {
  memory: {
    total: number
    used: number
    available: number
    percentage: number
  }
  cpu: {
    percentage: number
    cores: number
  }
  disk: {
    total: number
    used: number
    free: number
    percentage: number
  }
  runtime: {
    goroutines: number
    threads: number
    gc_pause_count: number
    mem_alloc: number
    mem_sys: number
  }
  // Optional background-pipeline sections (omitted by the API when the
  // corresponding provider is not wired)
  geo?: {
    provider?: string
    queue_pending: number
    queued_in_memory: number
    batch_requests_last_minute: number
    batch_requests_limit: number
    usage_percent_1m: number
    ips_updated_last_10m: number
  } | null
  health_check?: {
    queue_pending: number
    processed_last_10m: number
    checks_last_minute: number
    success_percent_1m: number
  } | null
  global_health_check?: {
    enabled: boolean
    interval_minutes: number
    is_running: boolean
    last_started_at?: string | null
    last_finished_at?: string | null
    last_status: "idle" | "ok" | "error"
    last_duration_ms: number
    last_error?: string | null
    next_run_at?: string | null
    last_checked_proxies: number
  } | null
  cleanup?: {
    log: {
      enabled: boolean
      last_run_at?: string | null
      last_status: "idle" | "ok" | "error"
      last_duration_ms: number
      next_run_at?: string | null
      retention_days: number
      compression_after_days: number
      last_error?: string | null
    } | null
    proxy: {
      enabled: boolean
      last_run_at?: string | null
      last_status: "idle" | "ok" | "error"
      last_duration_ms: number
      next_run_at?: string | null
      deleted_proxies: number
      max_failed_days: number
      min_success_rate: number
      cleanup_interval_hours: number
      last_error?: string | null
    } | null
  } | null
}

export interface Settings {
  authentication: {
    enabled: boolean
    username: string
    password: string
  }
  rotation: {
    method: "random" | "roundrobin" | "least_conn" | "time_based"
    time_based?: {
      interval: number
    }
    remove_unhealthy: boolean
    fallback: boolean
    fallback_max_retries: number
    follow_redirect: boolean
    timeout: number
    retries: number
    allowed_protocols: string[]
    max_response_time: number
    min_success_rate: number
  }
  rate_limit: {
    enabled: boolean
    interval: number
    max_requests: number
  }
  healthcheck: {
    timeout: number
    workers: number
    url: string
    status: number
    headers: string[]
    strict_tls: boolean
    strategy?: string
    strategy_value?: string
  }
  global_health_check: {
    enabled: boolean
    interval_minutes: number
  }
  log_retention: {
    enabled: boolean
    retention_days: number
    compression_after_days: number
    cleanup_interval_hours: number
  }
  proxy_cleanup: {
    enabled: boolean
    max_failed_days: number
    min_success_rate: number
    cleanup_interval_hours: number
  }
  geoip: {
    provider: "ip-api" | "maxmind"
    maxmind_license_key: string
    maxmind_db_path: string
    maxmind_url?: string
    auto_update: boolean
    update_interval_hours: number
    last_updated_at?: string
  }
}

export interface AuthResponse {
  token: string
  user: {
    username: string
  }
}

export interface ApiError {
  error: string
  details?: string
}

// Request Types
export interface AddProxyRequest {
  address: string
  protocol: "http" | "https" | "socks4" | "socks4a" | "socks5"
  username?: string
  password?: string
  tags?: string[]
}

export interface UpdateProxyRequest {
  address?: string
  protocol?: "http" | "https" | "socks4" | "socks4a" | "socks5"
  username?: string
  password?: string
  tags?: string[]
}

export interface BulkTagRequest {
  ids: number[]
  add?: string[]
  remove?: string[]
}

export interface BulkProxyRequest {
  proxies: AddProxyRequest[]
}

export interface BulkDeleteRequest {
  ids: number[]
}

export interface ProxyTestResult {
  id: number
  address: string
  status: "active" | "failed"
  response_time?: number
  error?: string
  tested_at: string
  duration?: number // Alias for response_time for better clarity
}

// ── Proxy Sources ──────────────────────────────────────────────────────────
// Provider-backed sources (core/internal/providers). The backend describes
// each provider's config fields; secrets come back masked.
export type SourceProvider = string

export type ProviderFieldType = "text" | "secret" | "select" | "multiselect" | "country" | "number" | "bool"

export interface ProviderField {
  key: string
  label: string
  type: ProviderFieldType
  required: boolean
  options?: { value: string; label: string }[]
  default?: unknown
  help?: string
}

export interface ProviderInfo {
  id: string
  name: string
  description: string
  website: string
  promo?: string
  sponsor: boolean
  // What the provider supports, computed by the backend: "targeting",
  // "balance", "preview".
  capabilities: string[]
  fields: ProviderField[]
}

// One balance figure a provider reports. The UI renders by kind, never by key.
export interface Meter {
  key: string
  label: string
  kind: "money" | "bytes" | "count" | "date"
  value?: number // money in minor units; bytes; count
  limit?: number
  currency?: string // ISO 4217; empty = unknown
  date?: string // for "date", e.g. plan expiry
}

export interface SourceAlertRule {
  id: number
  source_id: number
  meter_key: string
  below: number // meter unit; days left for date meters
  enabled: boolean
  webhook_url: string
  webhook_method: "POST" | "GET"
  cooldown_minutes: number
  last_fired_at?: string
}

export interface UpsertSourceAlertRuleRequest {
  enabled: boolean
  below: number
  webhook_url: string
  webhook_method?: "POST" | "GET"
  cooldown_minutes?: number
}

export interface TargetPreview {
  address: string
  username: string
  password: string // masked by the API
}

export type ProviderConfig = Record<string, unknown>

export interface ProxySource {
  id: number
  name: string
  url: string
  protocol: "http" | "https" | "socks4" | "socks4a" | "socks5"
  provider?: SourceProvider
  provider_config?: ProviderConfig
  enabled: boolean
  interval_minutes: number
  last_fetched_at?: string
  last_count: number        // newly imported on last fetch
  last_total: number        // total lines returned on last fetch
  last_error?: string
  cleanup_enabled: boolean
  cleanup_days: number
  balance?: Meter[]           // last good balance (providers with "balance")
  balance_checked_at?: string
  balance_error?: string      // the latest check failed; balance is the previous one
  created_at: string
  updated_at: string
}

export interface CreateSourceRequest {
  name: string
  url: string
  protocol: "http" | "https" | "socks4" | "socks4a" | "socks5"
  provider?: SourceProvider
  provider_config?: ProviderConfig
  enabled: boolean
  interval_minutes: number
  cleanup_enabled?: boolean
  cleanup_days?: number
}

export interface UpdateSourceRequest {
  name?: string
  url?: string
  protocol?: string
  provider_config?: ProviderConfig // empty or masked keys keep the stored ones
  enabled?: boolean
  interval_minutes?: number
  cleanup_enabled?: boolean
  cleanup_days?: number
}

// ── Proxy Pools ────────────────────────────────────────────────────────────
export interface ProxyPool {
  id: number
  name: string
  description: string
  country_code?: string
  region_name?: string
  city_name?: string
  rotation_method: "roundrobin" | "random" | "stick"
  stick_count: number
  health_check_url: string
  health_check_cron: string
  health_check_enabled: boolean
  auto_sync: boolean
  sync_mode: "auto" | "manual"
  enabled: boolean
  total_proxies: number
  active_proxies: number
  failed_proxies: number
  geo_filters?: GeoFilter[]
  isp_filters?: string[]
  tag_filters?: string[]
  default_target?: PoolTarget
  created_at: string
  updated_at: string
}

// A pool's default residential target; client targets override it per field.
export interface PoolTarget {
  country?: string
  city?: string
  sticky_minutes?: number // 0/absent = new exit per request
}

export interface PoolAlertRule {
  id: number
  pool_id: number
  enabled: boolean
  min_active_proxies: number
  webhook_url: string
  webhook_method: "POST" | "GET"
  last_fired_at?: string
  cooldown_minutes: number
  created_at: string
  updated_at: string
}

export interface CreatePoolAlertRuleRequest {
  enabled: boolean
  min_active_proxies: number
  webhook_url: string
  webhook_method?: "POST" | "GET"
  cooldown_minutes?: number
}

export interface PoolProxy {
  proxy_id: number
  address: string
  protocol: string
  status: string
  country_code?: string
  country_name?: string
  region_name?: string
  city_name?: string
  isp?: string
  requests: number
  success_rate: number
  avg_response_time: number
  last_check?: string
  added_at: string
}

export interface GeoSummaryItem {
  country_code: string
  country_name: string
  region_name: string
  city_name: string
  total: number
  active: number
}

export interface GeoCityItem {
  city_name: string
  region_name: string
  total: number
  active: number
}

export interface GeoFilter {
  country_code: string
  city_name?: string
}

export interface PoolHealthCheckResult {
  pool_id: number
  pool_name: string
  checked: number
  active: number
  failed: number
  results: ProxyTestResult[]
  started_at: string
  finished_at: string
}

export type HCJobStatus = "pending" | "running" | "done" | "failed"

export type HCJobKind = "pool" | "proxy" | "orphan" | "idle" | "force_cleanup"

export interface HCJob {
  id: string
  kind?: HCJobKind
  pool_id: number
  pool_name: string
  status: HCJobStatus
  progress: number
  total: number
  active: number
  failed: number
  check_url: string
  workers: number
  error?: string
  started_at: string
  updated_at: string
  finished_at?: string
  results?: ProxyTestResult[]
}

export interface ForceCleanupStartResponse {
  job_id: string | null
  status: string
  total: number
  already_running: boolean
}

// ── Proxy Users ────────────────────────────────────────────────────────────
export interface ProxyUser {
  id: number
  username: string
  enabled: boolean
  allow_working_proxies_export?: boolean
  allow_mcp?: boolean
  main_pool_id?: number
  main_pool_name?: string
  fallback_pool_ids: number[]
  max_retries: number
  requests_per_minute: number
  created_at: string
  updated_at: string
}

export interface CreateProxyUserRequest {
  username: string
  password: string
  enabled: boolean
  allow_working_proxies_export?: boolean
  allow_mcp?: boolean
  main_pool_id?: number | null
  fallback_pool_ids: number[]
  max_retries: number
  requests_per_minute?: number
}

export interface UpdateProxyUserRequest {
  password?: string
  enabled?: boolean
  allow_working_proxies_export?: boolean
  allow_mcp?: boolean
  main_pool_id?: number | null
  fallback_pool_ids?: number[]
  max_retries?: number
  requests_per_minute?: number
}

export interface CreatePoolRequest {
  name: string
  description?: string
  country_code?: string
  region_name?: string
  city_name?: string
  geo_filters?: GeoFilter[]
  isp_filters?: string[]
  tag_filters?: string[]
  rotation_method: "roundrobin" | "random" | "stick"
  stick_count: number
  health_check_url?: string
  health_check_cron?: string
  health_check_enabled: boolean
  auto_sync: boolean
  sync_mode?: "auto" | "manual"
  enabled: boolean
  default_target?: PoolTarget | null // null clears it on update
}

export interface ProxyWithTags {
  id: number
  address: string
  protocol: string
  status: string
  tags: string[]
  country_code?: string
  country_name?: string
  city_name?: string
  isp?: string
}

// GET /health (public). timescale=false means plain PostgreSQL: no compression.
export interface HealthStatus {
  status: string
  version: string
  uptime: number
  timescale: boolean
}
