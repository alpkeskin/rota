import {
  Proxy,
  ProxiesResponse,
  DashboardStats,
  ChartResponse,
  LogsResponse,
  LogEntry,
  SystemMetrics,
  Settings,
  AuthResponse,
  AddProxyRequest,
  UpdateProxyRequest,
  BulkProxyRequest,
  BulkDeleteRequest,
  BulkTagRequest,
  ProxyTestResult,
  ProxySource,
  CreateSourceRequest,
  UpdateSourceRequest,
  ProxyPool,
  PoolProxy,
  GeoSummaryItem,
  GeoCityItem,
  HCJob,
  CreatePoolRequest,
  ProxyUser,
  CreateProxyUserRequest,
  UpdateProxyUserRequest,
  PoolAlertRule,
  CreatePoolAlertRuleRequest,
  HealthStatus,
  ProviderInfo,
  ProviderConfig,
  SourceAlertRule,
  UpsertSourceAlertRuleRequest,
  TargetPreview,
  ForceCleanupStartResponse,
} from "./types"

// Empty by default → same-origin: the browser calls /api and /ws on whatever
// host serves the dashboard, and the bundled reverse proxy forwards them to the
// core. This removes the build-time API URL that used to break remote logins.
// For `pnpm dev` (dashboard and core on separate ports), set
// NEXT_PUBLIC_API_URL=http://localhost:8001 in dashboard/.env.local.
const API_BASE_URL = process.env.NEXT_PUBLIC_API_URL || ""

/** fetch, but a network failure says what failed instead of the browser's "Failed to fetch". */
async function reach(url: string, init?: RequestInit): Promise<Response> {
  try {
    return await fetch(url, init)
  } catch (err) {
    if (err instanceof TypeError) throw new Error("Can't reach the Rota API. Check that the core service is running, then try again.")
    throw err
  }
}

class ApiClient {
  private baseUrl: string
  private token: string | null = null

  constructor(baseUrl: string = API_BASE_URL) {
    this.baseUrl = baseUrl
    // Load token from localStorage if available
    if (typeof window !== "undefined") {
      this.token = localStorage.getItem("auth_token")
    }
  }

  setToken(token: string) {
    this.token = token
    if (typeof window !== "undefined") {
      localStorage.setItem("auth_token", token)
    }
  }

  clearToken() {
    this.token = null
    if (typeof window !== "undefined") {
      localStorage.removeItem("auth_token")
    }
  }

  private getHeaders(): HeadersInit {
    const headers: HeadersInit = {
      "Content-Type": "application/json",
    }
    if (this.token) {
      headers["Authorization"] = `Bearer ${this.token}`
    }
    return headers
  }

  private async request<T>(
    endpoint: string,
    options: RequestInit = {}
  ): Promise<T> {
    const url = `${this.baseUrl}${endpoint}`
    const response = await reach(url, {
      ...options,
      headers: {
        ...this.getHeaders(),
        ...options.headers,
      },
    })

    if (response.status === 401) {
      this.clearToken()
      if (typeof window !== "undefined") {
        window.location.href = "/login?reason=session_expired"
      }
      throw new Error("Session expired. Please log in again.")
    }

    if (!response.ok) {
      const error = await response.json().catch(() => ({
        error: `HTTP ${response.status}: ${response.statusText}`,
      }))
      throw new Error(error.error || error.message || "Request failed")
    }

    // Handle 204 No Content
    if (response.status === 204) {
      return {} as T
    }

    return response.json()
  }

  // Authentication
  async login(username: string, password: string): Promise<AuthResponse> {
    const response = await this.request<AuthResponse>("/api/v1/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    })
    this.setToken(response.token)
    return response
  }

  async getAdminInfo(): Promise<{ username: string; env_managed?: boolean }> {
    return this.request("/api/v1/auth/me")
  }

  async changePassword(opts: {
    current_password: string
    new_password: string
    new_username?: string
  }): Promise<{ message: string; username: string; token: string }> {
    const res = await this.request<{ message: string; username: string; token: string }>(
      "/api/v1/auth/change-password",
      { method: "POST", body: JSON.stringify(opts) }
    )
    // Update stored token so session stays valid after username/password change
    this.setToken(res.token)
    return res
  }

  // Dashboard
  async getDashboardStats(): Promise<DashboardStats> {
    return this.request<DashboardStats>("/api/v1/dashboard/stats")
  }

  async getResponseTimeChart(interval: string = "4h"): Promise<ChartResponse> {
    return this.request<ChartResponse>(
      `/api/v1/dashboard/charts/response-time?interval=${interval}`
    )
  }

  async getSuccessRateChart(interval: string = "4h"): Promise<ChartResponse> {
    return this.request<ChartResponse>(
      `/api/v1/dashboard/charts/success-rate?interval=${interval}`
    )
  }

  // Proxies
  async getProxies(params?: {
    page?: number
    limit?: number
    search?: string
    status?: string
    protocol?: string
    country_code?: string
    sort?: string
    order?: "asc" | "desc"
  }): Promise<ProxiesResponse> {
    const searchParams = new URLSearchParams()
    if (params) {
      Object.entries(params).forEach(([key, value]) => {
        if (value !== undefined) {
          searchParams.append(key, value.toString())
        }
      })
    }
    const query = searchParams.toString()
    return this.request<ProxiesResponse>(
      `/api/v1/proxies${query ? `?${query}` : ""}`
    )
  }

  async addProxy(proxy: AddProxyRequest): Promise<Proxy> {
    return this.request<Proxy>("/api/v1/proxies", {
      method: "POST",
      body: JSON.stringify(proxy),
    })
  }

  async updateProxy(id: number, proxy: UpdateProxyRequest): Promise<Proxy> {
    return this.request<Proxy>(`/api/v1/proxies/${id}`, {
      method: "PUT",
      body: JSON.stringify(proxy),
    })
  }

  async deleteProxy(id: number): Promise<void> {
    return this.request<void>(`/api/v1/proxies/${id}`, {
      method: "DELETE",
    })
  }

  async bulkAddProxies(request: BulkProxyRequest): Promise<{
    created: number
    failed: number
    results: Array<{ address: string; status: string; id?: string }>
  }> {
    return this.request("/api/v1/proxies/bulk", {
      method: "POST",
      body: JSON.stringify(request),
    })
  }

  async bulkDeleteProxies(request: BulkDeleteRequest): Promise<{
    deleted: number
    message: string
  }> {
    return this.request("/api/v1/proxies/bulk-delete", {
      method: "POST",
      body: JSON.stringify(request),
    })
  }

  async bulkTagProxies(request: BulkTagRequest): Promise<{
    updated: number
    message: string
  }> {
    return this.request("/api/v1/proxies/bulk-tags", {
      method: "POST",
      body: JSON.stringify(request),
    })
  }

  async deleteAllProxies(): Promise<{ deleted: number }> {
    return this.request("/api/v1/proxies", { method: "DELETE" })
  }

  async testProxy(id: number): Promise<ProxyTestResult> {
    return this.request<ProxyTestResult>(`/api/v1/proxies/${id}/test`, {
      method: "POST",
    })
  }

  async exportProxies(format: "txt" | "json" | "csv" = "txt", status?: string): Promise<Blob> {
    const params = new URLSearchParams({ format })
    if (status) params.append("status", status)

    const response = await reach(
      `${this.baseUrl}/api/v1/proxies/export?${params.toString()}`,
      {
        headers: this.getHeaders(),
      }
    )

    if (!response.ok) {
      throw new Error("Export failed")
    }

    return response.blob()
  }

  async reloadProxies(): Promise<{ status: string; message: string }> {
    return this.request("/api/v1/proxies/reload", {
      method: "POST",
    })
  }

  async startForceCleanup(): Promise<ForceCleanupStartResponse> {
    return this.request<ForceCleanupStartResponse>("/api/v1/proxies/cleanup/force", {
      method: "POST",
    })
  }

  async getProxyTestJob(jobId: string): Promise<HCJob> {
    return this.request<HCJob>(`/api/v1/proxies/test/${jobId}`)
  }

  async startProxyHealthCheck(
    proxyIds: number[],
    workers = 20
  ): Promise<{ job_id: string; status: string; total: number }> {
    return this.request("/api/v1/proxies/test/bulk", {
      method: "POST",
      body: JSON.stringify({ proxy_ids: proxyIds, workers }),
    })
  }

  async startGlobalHealthCheck(): Promise<{
    job_id: string
    status: string
    total: number
  }> {
    return this.request("/api/v1/proxies/test/global", {
      method: "POST",
    })
  }

  async startIdleOrphanHealthCheck(): Promise<{
    job_id: string
    status: string
    total: number
  }> {
    return this.request("/api/v1/proxies/test/idle", {
      method: "POST",
    })
  }

  async runProxyCleanupNow(): Promise<{ deleted: number }> {
    return this.request("/api/v1/proxies/cleanup/run", {
      method: "POST",
    })
  }

  // Logs
  async getLogs(params?: {
    page?: number
    limit?: number
    level?: string
    search?: string
    source?: string
    start_time?: string
    end_time?: string
  }): Promise<LogsResponse> {
    const searchParams = new URLSearchParams()
    if (params) {
      Object.entries(params).forEach(([key, value]) => {
        if (value !== undefined) {
          searchParams.append(key, value.toString())
        }
      })
    }
    const query = searchParams.toString()
    return this.request<LogsResponse>(`/api/v1/logs${query ? `?${query}` : ""}`)
  }

  async exportLogs(format: "txt" | "json" = "txt", params?: {
    level?: string
    source?: string
    start_time?: string
    end_time?: string
  }): Promise<Blob> {
    const searchParams = new URLSearchParams({ format })
    if (params) {
      Object.entries(params).forEach(([key, value]) => {
        if (value !== undefined) {
          searchParams.append(key, value.toString())
        }
      })
    }

    const response = await reach(
      `${this.baseUrl}/api/v1/logs/export?${searchParams.toString()}`,
      {
        headers: this.getHeaders(),
      }
    )

    if (!response.ok) {
      throw new Error("Export failed")
    }

    return response.blob()
  }

  // System Metrics
  async getSystemMetrics(): Promise<SystemMetrics> {
    return this.request<SystemMetrics>("/api/v1/metrics/system")
  }

  async getHealth(): Promise<HealthStatus> {
    return this.request<HealthStatus>("/health")
  }

  // Settings
  async getSettings(): Promise<Settings> {
    return this.request<Settings>("/api/v1/settings")
  }

  async updateSettings(settings: Partial<Settings>): Promise<{
    message: string
    config: Settings
  }> {
    return this.request("/api/v1/settings", {
      method: "PUT",
      body: JSON.stringify(settings),
    })
  }

  async resetSettings(): Promise<{
    message: string
    config: Settings
  }> {
    return this.request("/api/v1/settings/reset", {
      method: "POST",
    })
  }

  async updateGeoIPDB(): Promise<{ message: string }> {
    return this.request<{ message: string }>("/api/v1/settings/geoip/update-db", {
      method: "POST",
    })
  }

  // ── Proxy Sources ─────────────────────────────────────────────────────────
  async getProviders(): Promise<{ providers: ProviderInfo[] }> {
    return this.request("/api/v1/providers")
  }

  // Public, no auth: usable directly as an <img> src. 404 when the provider has no logo.
  providerLogoUrl(id: string): string {
    return `${this.baseUrl}/api/v1/providers/${encodeURIComponent(id)}/logo`
  }

  async getSources(): Promise<{ sources: ProxySource[] }> {
    return this.request("/api/v1/sources")
  }

  async createSource(req: CreateSourceRequest): Promise<ProxySource> {
    return this.request("/api/v1/sources", { method: "POST", body: JSON.stringify(req) })
  }

  async updateSource(id: number, req: UpdateSourceRequest): Promise<ProxySource> {
    return this.request(`/api/v1/sources/${id}`, { method: "PUT", body: JSON.stringify(req) })
  }

  async deleteSource(id: number): Promise<void> {
    return this.request(`/api/v1/sources/${id}`, { method: "DELETE" })
  }

  async fetchSourceNow(id: number): Promise<{ source: ProxySource; imported: number }> {
    return this.request(`/api/v1/sources/${id}/fetch`, { method: "POST" })
  }

  async refreshSourceBalance(id: number): Promise<ProxySource> {
    return this.request(`/api/v1/sources/${id}/balance/refresh`, { method: "POST" })
  }

  async listSourceAlertRules(id: number): Promise<SourceAlertRule[]> {
    return this.request(`/api/v1/sources/${id}/alert-rules`)
  }

  async upsertSourceAlertRule(id: number, meterKey: string, req: UpsertSourceAlertRuleRequest): Promise<SourceAlertRule> {
    return this.request(`/api/v1/sources/${id}/alert-rules/${encodeURIComponent(meterKey)}`, {
      method: "PUT",
      body: JSON.stringify(req),
    })
  }

  async deleteSourceAlertRule(id: number, meterKey: string): Promise<void> {
    return this.request(`/api/v1/sources/${id}/alert-rules/${encodeURIComponent(meterKey)}`, { method: "DELETE" })
  }

  // target is Rota's client syntax without the user, e.g. "country-us-session-abc123".
  async previewProviderTarget(providerId: string, config: ProviderConfig, target: string): Promise<TargetPreview> {
    return this.request(`/api/v1/providers/${encodeURIComponent(providerId)}/preview`, {
      method: "POST",
      body: JSON.stringify({ config, target }),
    })
  }

  async enrichGeo(): Promise<{ queued: number }> {
    return this.request("/api/v1/sources/enrich-geo", { method: "POST" })
  }

  // ── Proxy Pools ───────────────────────────────────────────────────────────
  async getPools(): Promise<{ pools: ProxyPool[] }> {
    return this.request("/api/v1/pools")
  }

  async getPool(id: number): Promise<ProxyPool> {
    return this.request(`/api/v1/pools/${id}`)
  }

  async createPool(req: CreatePoolRequest): Promise<ProxyPool> {
    return this.request("/api/v1/pools", { method: "POST", body: JSON.stringify(req) })
  }

  async updatePool(id: number, req: Partial<CreatePoolRequest>): Promise<ProxyPool> {
    return this.request(`/api/v1/pools/${id}`, { method: "PUT", body: JSON.stringify(req) })
  }

  async deletePool(id: number): Promise<void> {
    return this.request(`/api/v1/pools/${id}`, { method: "DELETE" })
  }

  async getPoolProxies(
    id: number,
    offset = 0,
    limit = 100
  ): Promise<{
    proxies: PoolProxy[]
    pagination: { page: number; limit: number; total: number; total_pages: number }
  }> {
    return this.request(`/api/v1/pools/${id}/proxies?offset=${offset}&limit=${limit}`)
  }

  async addPoolProxies(id: number, proxyIds: number[]): Promise<{ added: number }> {
    return this.request(`/api/v1/pools/${id}/proxies`, {
      method: "POST",
      body: JSON.stringify({ proxy_ids: proxyIds }),
    })
  }

  async removePoolProxies(id: number, proxyIds: number[]): Promise<{ removed: number }> {
    return this.request(`/api/v1/pools/${id}/proxies`, {
      method: "DELETE",
      body: JSON.stringify({ proxy_ids: proxyIds }),
    })
  }

  async syncPool(id: number): Promise<{ synced: number }> {
    return this.request(`/api/v1/pools/${id}/sync`, { method: "POST" })
  }

  async healthCheckPool(
    id: number,
    url?: string,
    workers?: number
  ): Promise<{ job_id: string; pool_id: number; status: string }> {
    return this.request(`/api/v1/pools/${id}/health-check`, {
      method: "POST",
      body: JSON.stringify({ url: url ?? "", workers: workers ?? 20 }),
    })
  }

  async getHealthCheckJob(poolId: number, jobId: string): Promise<HCJob> {
    return this.request(`/api/v1/pools/${poolId}/health-check/${jobId}`)
  }

  async getHealthCheckJobs(poolId: number): Promise<{ jobs: HCJob[] }> {
    return this.request(`/api/v1/pools/${poolId}/health-check/jobs`)
  }

  async getGeoSummary(): Promise<{ geo: GeoSummaryItem[] }> {
    return this.request("/api/v1/pools/geo-summary")
  }

  async getGeoByCountry(): Promise<{ geo: GeoSummaryItem[] }> {
    return this.request("/api/v1/pools/geo-countries")
  }

  async getGeoCities(countryCode: string): Promise<{ cities: GeoCityItem[] }> {
    return this.request(`/api/v1/pools/geo-cities/${countryCode}`)
  }

  // ── Proxy Users ───────────────────────────────────────────────────────────
  async getProxyUsers(): Promise<{ users: ProxyUser[] }> {
    return this.request("/api/v1/proxy-users")
  }

  async getProxyUser(id: number): Promise<ProxyUser> {
    return this.request(`/api/v1/proxy-users/${id}`)
  }

  async createProxyUser(req: CreateProxyUserRequest): Promise<ProxyUser> {
    return this.request("/api/v1/proxy-users", { method: "POST", body: JSON.stringify(req) })
  }

  async updateProxyUser(id: number, req: UpdateProxyUserRequest): Promise<ProxyUser> {
    return this.request(`/api/v1/proxy-users/${id}`, { method: "PUT", body: JSON.stringify(req) })
  }

  async deleteProxyUser(id: number): Promise<void> {
    return this.request(`/api/v1/proxy-users/${id}`, { method: "DELETE" })
  }

  // ── Pool Export ──────────────────────────────────────────────────────────
  async exportPool(poolId: number, format: "txt" | "csv" = "txt"): Promise<Blob> {
    const response = await reach(
      `${this.baseUrl}/api/v1/pools/${poolId}/export?format=${format}`,
      {
        headers: this.getHeaders(),
      }
    )

    if (!response.ok) {
      throw new Error("Export failed")
    }

    return response.blob()
  }

  // ── Alert Rules ──────────────────────────────────────────────────────────
  async getAlertRules(poolId: number): Promise<PoolAlertRule[]> {
    const data = await this.request<{ rules: PoolAlertRule[] }>(`/api/v1/pools/${poolId}/alert-rules`)
    return data.rules
  }

  async createAlertRule(poolId: number, req: CreatePoolAlertRuleRequest): Promise<PoolAlertRule> {
    return this.request(`/api/v1/pools/${poolId}/alert-rules`, {
      method: "POST",
      body: JSON.stringify(req),
    })
  }

  async updateAlertRule(poolId: number, ruleId: number, req: CreatePoolAlertRuleRequest): Promise<PoolAlertRule> {
    return this.request(`/api/v1/pools/${poolId}/alert-rules/${ruleId}`, {
      method: "PUT",
      body: JSON.stringify(req),
    })
  }

  async deleteAlertRule(poolId: number, ruleId: number): Promise<void> {
    return this.request(`/api/v1/pools/${poolId}/alert-rules/${ruleId}`, { method: "DELETE" })
  }

  // ── ISP / Tag lists ──────────────────────────────────────────────────────
  async getISPList(q?: string): Promise<string[]> {
    const qs = q ? `?q=${encodeURIComponent(q)}` : ""
    const data = await this.request<{ isps: string[] }>(`/api/v1/pools/isp-list${qs}`)
    return data.isps
  }

  async getTagList(): Promise<string[]> {
    const data = await this.request<{ tags: string[] }>("/api/v1/pools/tag-list")
    return data.tags
  }

  // wsBase returns the ws(s):// origin for WebSocket connections.
  // When baseUrl is set (dev) it mirrors it; otherwise it derives a same-origin
  // URL from the current page so wss is used automatically under HTTPS.
  private wsBase(): string {
    if (this.baseUrl) return this.baseUrl.replace(/^http/, "ws")
    if (typeof window !== "undefined") {
      const proto = window.location.protocol === "https:" ? "wss:" : "ws:"
      return `${proto}//${window.location.host}`
    }
    return ""
  }

  // WebSocket connections
  //
  // Dashboard socket auto-reconnects with exponential backoff so live stats
  // resume after a transient drop. It returns a small handle instead of the raw
  // WebSocket because the underlying socket is replaced on each reconnect;
  // callers close the handle to tear everything down.
  createDashboardWebSocket(
    onMessage: (data: DashboardStats) => void,
    onStatus?: (connected: boolean) => void
  ): { close: () => void } {
    let ws: WebSocket | null = null
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let attempts = 0
    let closed = false

    const connect = () => {
      if (closed) return
      // TODO(AUD-22): the auth token is passed in the query string, so it can
      // leak into proxy/access logs. Once the backend accepts a short-lived
      // ticket or a Sec-WebSocket-Protocol subprotocol, pass the token via the
      // second `new WebSocket(url, protocols)` argument instead of the URL.
      const url = `${this.wsBase()}/ws/dashboard${this.token ? `?token=${this.token}` : ""}`
      ws = new WebSocket(url)

      ws.onopen = () => {
        attempts = 0
        onStatus?.(true)
      }

      ws.onmessage = (event) => {
        try {
          const data = JSON.parse(event.data)
          if (data.type === "stats_update") {
            onMessage(data.data)
          }
        } catch {
          // Ignore malformed (non-JSON) frames rather than throwing, which
          // would otherwise silently kill the onmessage handler.
        }
      }

      ws.onclose = () => {
        onStatus?.(false)
        if (closed) return
        // Exponential backoff, capped at 30s.
        const delay = Math.min(1000 * 2 ** attempts, 30000)
        attempts++
        reconnectTimer = setTimeout(connect, delay)
      }
    }

    connect()

    return {
      close: () => {
        closed = true
        if (reconnectTimer) clearTimeout(reconnectTimer)
        ws?.close()
      },
    }
  }

  createLogsWebSocket(
    onMessage: (log: LogEntry) => void,
    levels?: string[],
    source?: string
  ): WebSocket {
    const wsUrl = this.wsBase()
    // TODO(AUD-22): the auth token is passed in the query string, so it can leak
    // into proxy/access logs. Once the backend accepts a short-lived ticket or a
    // Sec-WebSocket-Protocol subprotocol, pass the token via the second
    // `new WebSocket(url, protocols)` argument instead of the URL.
    const ws = new WebSocket(`${wsUrl}/ws/logs${this.token ? `?token=${this.token}` : ""}`)

    ws.onopen = () => {
      if (levels && levels.length > 0 || source) {
        ws.send(JSON.stringify({
          action: "filter",
          levels: levels || [],
          source: source || ""
        }))
      }
    }

    ws.onmessage = (event) => {
      try {
        const log = JSON.parse(event.data)
        onMessage(log)
      } catch {
        // Ignore malformed (non-JSON) frames.
      }
    }

    return ws
  }
}

// Export singleton instance
export const api = new ApiClient()

// Export class for custom instances
export { ApiClient }
