package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/api/handlers"
	"github.com/alpkeskin/rota/core/internal/checkstats"
	"github.com/alpkeskin/rota/core/internal/config"
	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/mcp"
	"github.com/alpkeskin/rota/core/internal/proxy"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/internal/services"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/alpkeskin/rota/core/docs"

	// Import for swagger documentation
	_ "github.com/alpkeskin/rota/core/internal/models"
)

// ProxyServer interface for reloading proxy pool
type ProxyServer interface {
	ReloadSettings(ctx context.Context) error
	InvalidateUser(username string)
	AllowIP(ip string) bool
}

// Server represents the API server
type Server struct {
	router            *chi.Mux
	server            *http.Server
	logger            *logger.Logger
	db                *database.DB
	port              int
	jwtKey            *handlers.SigningKey
	authRL            *authRateLimiter
	mcpRL             *authRateLimiter // /mcp sign-ins: per-IP only, apart from the admin login
	mcpHandler        *mcp.Handler
	corsOrigins       []string
	trustProxyHeaders bool

	// Proxy server reference for reloading
	proxyServer ProxyServer

	// cancelServices stops all background services (source/pool/alert/cleanup)
	// on shutdown, before the DB connection is closed (see AUD-6).
	cancelServices context.CancelFunc

	// Handlers
	authHandler          *handlers.AuthHandler
	healthHandler        *handlers.HealthHandler
	dashboardHandler     *handlers.DashboardHandler
	proxyHandler         *handlers.ProxyHandler
	logsHandler          *handlers.LogsHandler
	settingsHandler      *handlers.SettingsHandler
	websocketHandler     *handlers.WebSocketHandler
	metricsHandler       *handlers.MetricsHandler
	documentationHandler *handlers.DocumentationHandler
	sourceHandler        *handlers.SourceHandler
	providerHandler      *handlers.ProviderHandler
	poolHandler          *handlers.PoolHandler
	userHandler          *handlers.UserHandler
}

// New creates a new API server instance
func New(cfg *config.Config, log *logger.Logger, db *database.DB) *Server {
	// Initialize repositories
	proxyRepo := repository.NewProxyRepository(db)
	logRepo := repository.NewLogRepository(db)
	settingsRepo := repository.NewSettingsRepository(db)
	dashboardRepo := repository.NewDashboardRepository(db)
	sourceRepo := repository.NewSourceRepository(db)
	poolRepo := repository.NewPoolRepository(db)
	userRepo := repository.NewUserRepository(db)
	adminRepo := repository.NewAdminRepository(db)

	// Seed admin credentials from env on first start (no-op if already seeded).
	// If the password was auto-generated (ROTA_ADMIN_PASSWORD unset), surface it
	// loudly in the logs — it's the only time it's ever shown.
	if seeded, err := adminRepo.Seed(context.Background(), cfg.AdminUser, cfg.AdminPass); err != nil {
		log.Warn("failed to seed admin credentials", "error", err)
	} else if seeded && cfg.AdminPassGenerated {
		log.Warn("======================================================")
		log.Warn("Generated admin password — save it now, shown only once",
			"username", cfg.AdminUser, "password", cfg.AdminPass)
		log.Warn("Change it anytime via Settings → Admin Account")
		log.Warn("======================================================")
	}

	// An explicitly set ROTA_ADMIN_PASSWORD is the recovery path for a lost
	// password: it wins over whatever is stored. A generated one never does.
	adminReset := false
	if !cfg.AdminPassGenerated {
		if changed, err := adminRepo.ResetFromEnv(context.Background(), cfg.AdminUser, cfg.AdminPass); err != nil {
			log.Warn("failed to apply admin credentials from env", "error", err)
		} else if changed {
			log.Warn("admin credentials reset from ROTA_ADMIN_USER/ROTA_ADMIN_PASSWORD; unset ROTA_ADMIN_PASSWORD to keep dashboard changes")
			adminReset = true
		}
	}

	// The JWT signing key is persisted in the database so a restart (deploy,
	// crash, `docker restart`) does not log every dashboard session out.
	// JWT_SECRET overrides it for operators who manage the key themselves.
	// A password change rotates the key (revoking older tokens): persisted
	// unless JWT_SECRET pins it, then in memory until the next restart.
	secrets := repository.NewSecretRepository(db)
	newSecret := secrets.RotateJWTSecret
	jwtSecret := cfg.JWTSecret
	if jwtSecret != "" {
		newSecret = func(context.Context) (string, error) { return generateJWTSecret(), nil }
	} else {
		var secret string
		var err error
		if adminReset {
			// The env reset is the recovery path after a leak: revoke old tokens.
			secret, err = secrets.RotateJWTSecret(context.Background())
		} else {
			var created bool
			secret, created, err = secrets.EnsureJWTSecret(context.Background())
			if created {
				log.Info("generated and stored a new JWT secret")
			}
		}
		if err != nil {
			log.Warn("failed to load persisted JWT secret; sessions will not survive this restart", "error", err)
			secret = generateJWTSecret()
		}
		jwtSecret = secret
	}
	jwtKey := handlers.NewSigningKey(jwtSecret)

	// Create usage tracker for health checks
	tracker := proxy.NewUsageTracker(proxyRepo)

	// Create health checker for testing proxies
	healthChecker := proxy.NewHealthChecker(proxyRepo, settingsRepo, tracker, log)

	// GeoIP + source + pool services
	geoSvc := services.NewGeoIPService(settingsRepo, log, cfg.GeoIP)
	sourceSvc := services.NewSourceService(sourceRepo, proxyRepo, poolRepo, geoSvc, log)
	// NOTE: Intentionally NOT wiring healthChecker into sourceSvc or starting a
	// global periodic health check. The global HealthChecker uses a lenient
	// 60s timeout and was flapping pool-marked 'failed' proxies back to 'active',
	// putting dead proxies back into rotation. Pool-level health checks (cron-
	// scheduled per pool in PoolService) are the single source of truth.
	poolSvc := services.NewPoolService(poolRepo, proxyRepo, healthChecker, log)
	// Route pool-sweep check results through the same batched result writer as
	// the health checker (kind=pool), so a pool sweep no longer writes one
	// UPDATE per proxy.
	poolSvc.SetHealthCheckResultWriter(healthChecker.ResultWriter())
	// Apply the global health-check body-validation strategy to pool sweeps
	// too, so a proxy answering 200 with junk (HTML captive-portal pages) is
	// not kept "active" by the single source of truth.
	poolSvc.SetHealthCheckBodyStrategy(healthChecker.BodyStrategy)
	forceCleanupSvc := services.NewForceCleanupService(proxyRepo, log)
	// Created here (before the handlers) so the proxy handler can offer a
	// manual "cleanup now"; the background loop is started below.
	cleanupSvc := services.NewProxyCleanupService(proxyRepo, settingsRepo, log)

	// Initialize handlers
	authHandler := handlers.NewAuthHandler(settingsRepo, adminRepo, log, jwtKey, newSecret, !cfg.AdminPassGenerated)
	healthHandler := handlers.NewHealthHandler(db, proxyRepo, log)
	dashboardHandler := handlers.NewDashboardHandler(dashboardRepo, proxyRepo, log)
	proxyHandler := handlers.NewProxyHandler(proxyRepo, healthChecker, forceCleanupSvc, cleanupSvc, log)
	// Drop cached upstream transports when a proxy is changed/removed so stale
	// credentials aren't reused by the proxy engine (AUD-16).
	proxyHandler.SetCacheInvalidator(proxy.ClearTransportCache)
	logsHandler := handlers.NewLogsHandler(logRepo, log)
	settingsHandler := handlers.NewSettingsHandler(settingsRepo, log, nil) // onUpdate set below
	settingsHandler.SetGeoIPService(geoSvc)
	websocketHandler := handlers.NewWebSocketHandler(dashboardRepo, proxyRepo, logRepo, log, cfg.CORSAllowedOrigins)
	metricsHandler := handlers.NewMetricsHandler(log,
		func() *handlers.GeoMetrics {
			s := geoSvc.Metrics()
			return &handlers.GeoMetrics{
				Provider:             s.Provider,
				QueuePending:         s.QueuePending,
				QueuedInMemory:       s.QueuedInMemory,
				BatchRequestsLastMin: s.BatchRequestsLastMin,
				BatchRequestsLimit:   s.BatchRequestsLimit,
				UsagePercent1m:       s.UsagePercent1m,
				IPsUpdatedLast10m:    s.IPsUpdatedLast10m,
			}
		},
		func() checkstats.Snapshot { return checkstats.BuildSnapshot(services.GetJobStore().QueuePending()) },
		checkstats.GetGlobalHealthCheckSnapshot,
		checkstats.GetCleanupMetrics,
	)
	documentationHandler := handlers.NewDocumentationHandler()
	sourceHandler := handlers.NewSourceHandler(sourceRepo, sourceSvc, log)
	// Low-balance alerts are checked right after each successful balance read.
	sourceAlerts := services.NewSourceAlerts(sourceRepo, log)
	balanceSvc := services.NewBalanceService(sourceRepo, sourceAlerts.Check, log)
	sourceHandler.SetBalanceService(balanceSvc)
	poolHandler := handlers.NewPoolHandler(poolRepo, poolSvc, log)
	var s *Server
	userHandler := handlers.NewUserHandler(userRepo, poolRepo, log, func(username string) {
		if s.proxyServer != nil {
			s.proxyServer.InvalidateUser(username)
		}
		if s.mcpHandler != nil {
			s.mcpHandler.Forget(username)
		}
	})

	// Auth rate limiter (per-IP block + global lockout)
	authRL := newAuthRateLimiter(
		cfg.AuthIPMaxAttempts,
		cfg.AuthIPWindowMinutes,
		cfg.AuthIPBlockMinutes,
		cfg.AuthGlobalMaxPerMinute,
		cfg.AuthGlobalLockoutMin,
		cfg.TrustProxyHeaders,
		log,
	)

	mcpRL := newAuthRateLimiter(cfg.AuthIPMaxAttempts, cfg.AuthIPWindowMinutes, cfg.AuthIPBlockMinutes, 0, 0, cfg.TrustProxyHeaders, log)

	s = &Server{
		router:               chi.NewRouter(),
		logger:               log,
		db:                   db,
		port:                 cfg.APIPort,
		jwtKey:               jwtKey,
		authRL:               authRL,
		mcpRL:                mcpRL,
		corsOrigins:          cfg.CORSAllowedOrigins,
		trustProxyHeaders:    cfg.TrustProxyHeaders,
		authHandler:          authHandler,
		healthHandler:        healthHandler,
		dashboardHandler:     dashboardHandler,
		proxyHandler:         proxyHandler,
		logsHandler:          logsHandler,
		settingsHandler:      settingsHandler,
		websocketHandler:     websocketHandler,
		metricsHandler:       metricsHandler,
		documentationHandler: documentationHandler,
		sourceHandler:        sourceHandler,
		providerHandler:      handlers.NewProviderHandler(log),
		poolHandler:          poolHandler,
		userHandler:          userHandler,
	}

	// Background services run under a cancellable context so they can be
	// stopped on shutdown before the DB is closed (AUD-6). Their loops all
	// select on ctx.Done(). The global health-check scheduler is driven from
	// this same context so it stops on shutdown too.
	svcCtx, cancelServices := context.WithCancel(context.Background())
	s.cancelServices = cancelServices

	// Start the shared health-check job queue consumer; it lives for the
	// service context's lifetime (AUD-6).
	services.GetJobStore().Start(svcCtx, log)

	// Global (orphan) health-check scheduler, driven by persisted settings.
	// Changing the settings cancels the previous ticker before starting a new
	// one, so a settings edit restarts the schedule without leaking goroutines
	// or double-running.
	var globalHCMu sync.Mutex
	var globalHCCancel context.CancelFunc
	applyGlobalHealthCheckSettings := func(enabled bool, intervalMinutes int) {
		if intervalMinutes <= 0 {
			intervalMinutes = 30
		}
		interval := time.Duration(intervalMinutes) * time.Minute

		globalHCMu.Lock()
		defer globalHCMu.Unlock()

		if globalHCCancel != nil {
			globalHCCancel()
			globalHCCancel = nil
		}

		if !enabled {
			checkstats.SetGlobalHealthCheckConfig(false, 0)
			log.Info("orphan periodic health check disabled")
			return
		}

		checkstats.SetGlobalHealthCheckConfig(true, interval)
		runCtx, cancel := context.WithCancel(svcCtx)
		globalHCCancel = cancel

		go func(runCtx context.Context, runInterval time.Duration) {
			ticker := time.NewTicker(runInterval)
			defer ticker.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
					// Inline defer/recover (equivalent of safeworker.Call, which
					// is not available in this branch): a panicking tick must not
					// take down the scheduler.
					func() {
						defer func() {
							if r := recover(); r != nil {
								log.Error("global orphan health check tick panicked", "error", r)
							}
						}()
						startedAt := time.Now()
						checkstats.RecordGlobalHealthCheckStart(startedAt)
						// immediate=false: periodic runs use consecutive-failure
						// hysteresis (RecordHealthCheck), not immediate flips.
						job, err := services.RunOrphanHealthCheckAsync(context.Background(), healthChecker, false)
						if err != nil {
							checkstats.RecordGlobalHealthCheckFinish(startedAt, 0, err, runInterval)
							return
						}
						// Poll the job until it finishes; ticks that fire while a
						// run is in flight collapse into this wait (no overlap).
						for {
							select {
							case <-runCtx.Done():
								return
							case <-time.After(500 * time.Millisecond):
								statusJob, ok := services.GetJobStore().Get(job.ID)
								if !ok {
									return
								}
								if statusJob.Status == services.HCJobDone {
									checkstats.RecordGlobalHealthCheckFinish(startedAt, statusJob.Progress, nil, runInterval)
									return
								}
								if statusJob.Status == services.HCJobFailed {
									checkstats.RecordGlobalHealthCheckFinish(startedAt, statusJob.Progress, errors.New(statusJob.Error), runInterval)
									return
								}
							}
						}
					}()
				}
			}
		}(runCtx, interval)

		log.Info("orphan periodic health check enabled", "interval_minutes", intervalMinutes)
	}

	// Wire settings reload: when settings are updated via API, reload proxy
	// server, GeoIP service, and the global health-check scheduler.
	settingsHandler.SetOnUpdate(func(ctx context.Context) {
		if err := geoSvc.ReloadSettings(ctx); err != nil {
			log.Error("failed to reload geoip settings after update", "error", err)
		}
		if s.proxyServer != nil {
			if err := s.proxyServer.ReloadSettings(ctx); err != nil {
				log.Error("failed to reload proxy settings after update", "error", err)
			} else {
				log.Info("proxy settings reloaded after update")
			}
		}
		if cfg, err := settingsRepo.GetAll(ctx); err != nil {
			log.Error("failed to reload global healthcheck settings after update", "error", err)
		} else {
			applyGlobalHealthCheckSettings(cfg.GlobalHealthCheck.Enabled, cfg.GlobalHealthCheck.IntervalMinutes)
		}
	})

	// Alert watcher + proxy cleanup services
	alertWatcher := services.NewAlertWatcher(poolRepo, log)
	cleanupSvc.OnDeleted = proxy.ClearTransportCache

	geoSvc.StartAutoUpdate(svcCtx)
	sourceSvc.Start(svcCtx)
	balanceSvc.Start(svcCtx)
	poolSvc.Start(svcCtx)
	alertWatcher.Start(svcCtx)
	cleanupSvc.Start(svcCtx)

	// Start the global (orphan) health-check scheduler from persisted settings.
	// If the settings cannot be read, leave the scheduler disabled.
	if startCfg, err := settingsRepo.GetAll(context.Background()); err != nil {
		log.Error("failed to load settings for global healthcheck startup", "error", err)
		applyGlobalHealthCheckSettings(false, 0)
	} else {
		applyGlobalHealthCheckSettings(startCfg.GlobalHealthCheck.Enabled, startCfg.GlobalHealthCheck.IntervalMinutes)
	}

	s.setupMiddleware()
	s.mcpHandler = mcp.NewHandler(mcp.Deps{
		Users:    userRepo,
		ClientIP: mcpRL.clientIP,
		AllowIP: func(ip string) bool {
			return s.proxyServer == nil || s.proxyServer.AllowIP(ip)
		},
		ProxyPort:       cfg.ProxyPort,
		PublicProxyAddr: cfg.PublicProxyAddr,
		Logger:          log,
	})
	s.setupRoutes()

	s.server = &http.Server{
		Addr:         fmt.Sprintf(":%d", s.port),
		Handler:      s.router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 10 * time.Minute, // health checks on large pools can take several minutes
		IdleTimeout:  120 * time.Second,
	}

	return s
}

// setupMiddleware configures middleware for the API server
func (s *Server) setupMiddleware() {
	// Handle OPTIONS requests first (for CORS preflight)
	s.router.Use(OptionsMiddleware())

	// CORS middleware
	origins := s.corsOrigins
	if len(origins) == 0 {
		origins = []string{"*"}
	}
	s.router.Use(cors.Handler(cors.Options{
		AllowedOrigins:   origins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	s.router.Use(middleware.RequestID)
	// Only derive the client IP from X-Forwarded-For / X-Real-IP when explicitly
	// trusting an upstream reverse proxy; otherwise a directly-exposed API would
	// let clients spoof their apparent IP (AUD-20).
	if s.trustProxyHeaders {
		s.router.Use(middleware.RealIP)
	}
	s.router.Use(LoggerMiddleware(s.logger))
	s.router.Use(middleware.Recoverer)
	// No global timeout — health-check routes need minutes; individual routes handle their own timeouts
}

// setupRoutes configures all API routes
func (s *Server) setupRoutes() {
	// ── Fully public routes ────────────────────────────────────────────────
	s.router.Get("/health", s.healthHandler.Health)
	// Provider logos are public so the dashboard can use plain <img> tags.
	s.router.Get("/api/v1/providers/{id}/logo", s.providerHandler.Logo)

	// API Documentation (public — read-only reference)
	s.router.Get("/docs", s.documentationHandler.ServeDocumentation)
	s.router.Get("/api/v1/swagger.json", s.serveSwaggerJSON)

	// Working Proxy Pool Export (public endpoint authenticated via URL query params)
	s.router.Get("/api/v1/proxy-users/export-working-proxies", s.userHandler.ExportWorkingProxies)
	s.router.Get("/api/v1/users/working-proxies", s.userHandler.ExportWorkingProxies)

	// Auth: only login is public; everything else requires a valid JWT
	// Auth rate limiter wraps the login handler — per-IP block + global lockout
	s.router.With(s.authRL.Middleware()).Post("/api/v1/auth/login", s.authHandler.Login)

	// MCP for AI agents: proxy-user Basic auth, its own per-IP sign-in limiter.
	s.router.With(s.mcpRL.Middleware()).Handle("/mcp", s.mcpHandler)

	// ── Protected routes (JWT required) ────────────────────────────────────
	s.router.Route("/api/v1", func(r chi.Router) {
		r.Use(JWTMiddleware(s.jwtKey))

		// Auth (require token — change-password, whoami)
		r.Post("/auth/change-password", s.authHandler.ChangePassword)
		r.Get("/auth/me", s.authHandler.GetAdminInfo)

		// Health & Status
		r.Get("/status", s.healthHandler.Status)
		r.Get("/database/health", s.healthHandler.DatabaseHealth)
		r.Get("/database/stats", s.healthHandler.DatabaseStats)

		// System Metrics
		r.Get("/metrics/system", s.metricsHandler.GetSystemMetrics)

		// Dashboard endpoints
		r.Get("/dashboard/stats", s.dashboardHandler.GetStats)
		r.Get("/dashboard/charts/response-time", s.dashboardHandler.GetResponseTimeChart)
		r.Get("/dashboard/charts/success-rate", s.dashboardHandler.GetSuccessRateChart)

		// Proxy management
		r.Get("/proxies", s.proxyHandler.List)
		r.Post("/proxies", s.proxyHandler.Create)
		r.Post("/proxies/bulk", s.proxyHandler.BulkCreate)
		r.Post("/proxies/bulk-delete", s.proxyHandler.BulkDelete)
		r.Post("/proxies/bulk-tags", s.proxyHandler.BulkTag)
		r.Delete("/proxies", s.proxyHandler.DeleteAll)
		r.Get("/proxies/export", s.proxyHandler.Export)
		r.Put("/proxies/{id}", s.proxyHandler.Update)
		r.Delete("/proxies/{id}", s.proxyHandler.Delete)
		r.Post("/proxies/{id}/test", s.proxyHandler.Test)
		r.Post("/proxies/test/global", s.proxyHandler.TestGlobal)
		r.Post("/proxies/test/idle", s.proxyHandler.TestIdle)
		r.Post("/proxies/test/bulk", s.proxyHandler.TestBulk)
		r.Get("/proxies/test/{job_id}", s.proxyHandler.TestJobStatus)
		r.Post("/proxies/cleanup/run", s.proxyHandler.CleanupNow)
		r.Post("/proxies/cleanup/force", s.proxyHandler.ForceCleanup)
		r.Post("/proxies/reload", s.ReloadProxyPool)

		// System logs
		r.Get("/logs", s.logsHandler.List)
		r.Get("/logs/export", s.logsHandler.Export)

		// Settings
		r.Get("/settings", s.settingsHandler.Get)
		r.Put("/settings", s.settingsHandler.Update)
		r.Post("/settings/reset", s.settingsHandler.Reset)
		r.Post("/settings/geoip/update-db", s.settingsHandler.UpdateGeoIPDB)

		// Proxy Sources
		r.Get("/providers", s.providerHandler.List)
		r.Post("/providers/{id}/preview", s.providerHandler.Preview)
		r.Get("/sources", s.sourceHandler.List)
		r.Post("/sources", s.sourceHandler.Create)
		r.Put("/sources/{id}", s.sourceHandler.Update)
		r.Delete("/sources/{id}", s.sourceHandler.Delete)
		r.Post("/sources/{id}/fetch", s.sourceHandler.FetchNow)
		r.Post("/sources/{id}/balance/refresh", s.sourceHandler.RefreshBalance)
		r.Get("/sources/{id}/alert-rules", s.sourceHandler.ListAlertRules)
		r.Put("/sources/{id}/alert-rules/{meter_key}", s.sourceHandler.PutAlertRule)
		r.Delete("/sources/{id}/alert-rules/{meter_key}", s.sourceHandler.DeleteAlertRule)
		r.Post("/sources/enrich-geo", s.sourceHandler.EnrichGeo)

		// Proxy Users (per-user pool authentication)
		r.Get("/proxy-users", s.userHandler.List)
		r.Post("/proxy-users", s.userHandler.Create)
		r.Get("/proxy-users/{id}", s.userHandler.Get)
		r.Put("/proxy-users/{id}", s.userHandler.Update)
		r.Delete("/proxy-users/{id}", s.userHandler.Delete)

		// Proxy Pools
		r.Get("/pools", s.poolHandler.List)
		r.Post("/pools", s.poolHandler.Create)
		r.Get("/pools/geo-summary", s.poolHandler.GeoSummary)
		r.Get("/pools/geo-countries", s.poolHandler.GeoByCountry)
		r.Get("/pools/geo-cities/{country_code}", s.poolHandler.GeoCitiesByCountry)
		r.Get("/pools/isp-list", s.poolHandler.GetISPList)
		r.Get("/pools/tag-list", s.poolHandler.GetTagList)
		r.Get("/pools/{id}", s.poolHandler.Get)
		r.Put("/pools/{id}", s.poolHandler.Update)
		r.Delete("/pools/{id}", s.poolHandler.Delete)
		r.Get("/pools/{id}/proxies", s.poolHandler.GetProxies)
		r.Post("/pools/{id}/proxies", s.poolHandler.AddProxies)
		r.Delete("/pools/{id}/proxies", s.poolHandler.RemoveProxies)
		r.Post("/pools/{id}/sync", s.poolHandler.Sync)
		r.Get("/pools/{id}/export", s.poolHandler.Export)
		r.Post("/pools/{id}/health-check", s.poolHandler.HealthCheck)
		r.Get("/pools/{id}/health-check/jobs", s.poolHandler.HealthCheckJobs)
		r.Get("/pools/{id}/health-check/{job_id}", s.poolHandler.HealthCheckStatus)
		// Alert rules
		r.Get("/pools/{id}/alert-rules", s.poolHandler.ListAlertRules)
		r.Post("/pools/{id}/alert-rules", s.poolHandler.CreateAlertRule)
		r.Put("/pools/{id}/alert-rules/{rule_id}", s.poolHandler.UpdateAlertRule)
		r.Delete("/pools/{id}/alert-rules/{rule_id}", s.poolHandler.DeleteAlertRule)
	})

	// WebSocket routes — protected via token query param
	s.router.With(JWTMiddleware(s.jwtKey)).Get("/ws/dashboard", s.websocketHandler.DashboardWebSocket)
	s.router.With(JWTMiddleware(s.jwtKey)).Get("/ws/logs", s.websocketHandler.LogsWebSocket)
}

// Start starts the API server
func (s *Server) Start() error {
	s.logger.Info("starting API server", "port", s.port)

	if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("API server failed: %w", err)
	}

	return nil
}

// Shutdown gracefully shuts down the API server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down API server")
	// Stop background services first so no goroutine is mid-query when the
	// DB connection is closed by main() after Shutdown returns (AUD-6).
	if s.cancelServices != nil {
		s.cancelServices()
	}
	return s.server.Shutdown(ctx)
}

// SetProxyServer sets the proxy server reference after initialization
func (s *Server) SetProxyServer(ps ProxyServer) {
	s.proxyServer = ps
}

// ReloadProxyPool reloads the proxy pool from database
//
//	@Summary		Reload proxy pool
//	@Description	Reload proxy pool from database
//	@Tags			proxies
//	@Produce		json
//	@Success		200	{object}	map[string]interface{}	"Reload confirmation"
//	@Failure		500	{object}	models.ErrorResponse
//	@Failure		503	{object}	models.ErrorResponse
//	@Router			/proxies/reload [post]
func (s *Server) ReloadProxyPool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if s.proxyServer == nil {
		s.logger.Error("proxy server not initialized")
		http.Error(w, "proxy server not available", http.StatusServiceUnavailable)
		return
	}

	s.logger.Info("reloading proxy pool via API request")

	if err := s.proxyServer.ReloadSettings(ctx); err != nil {
		s.logger.Error("failed to reload proxy pool", "error", err)
		http.Error(w, fmt.Sprintf("failed to reload proxy pool: %v", err), http.StatusInternalServerError)
		return
	}

	s.logger.Info("proxy pool reloaded successfully")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"success","message":"Proxy pool reloaded successfully"}`))
}

// serveSwaggerJSON serves the OpenAPI spec embedded in the binary.
// Served from memory (not the filesystem) so it works regardless of the
// process working directory / deployment layout — see docs.SwaggerJSON (#20).
func (s *Server) serveSwaggerJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if len(docs.SwaggerJSON) == 0 {
		http.Error(w, "swagger spec unavailable", http.StatusInternalServerError)
		return
	}
	w.Write(docs.SwaggerJSON) //nolint:errcheck
}

// generateJWTSecret generates a cryptographically secure random JWT secret
func generateJWTSecret() string {
	// Generate 32 random bytes (256 bits)
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		// Fallback to timestamp-based random if crypto/rand fails
		return fmt.Sprintf("fallback-secret-%d", time.Now().UnixNano())
	}

	// Convert to hex string (64 characters)
	return hex.EncodeToString(bytes)
}
