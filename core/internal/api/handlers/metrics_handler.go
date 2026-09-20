package handlers

import (
	"encoding/json"
	"net/http"
	"runtime"
	"time"

	"github.com/alpkeskin/rota/core/internal/checkstats"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

// MetricsHandler handles system metrics requests
type MetricsHandler struct {
	logger           *logger.Logger
	geoProvider      func() *GeoMetrics
	hcProvider       func() checkstats.Snapshot
	globalHCProvider func() checkstats.GlobalHealthCheckSnapshot
	cleanupProvider  func() *checkstats.CleanupMetrics
}

// NewMetricsHandler creates a new metrics handler. The provider functions are
// optional (nil-safe) and supply the background-pipeline stats sections.
func NewMetricsHandler(
	log *logger.Logger,
	geoProvider func() *GeoMetrics,
	hcProvider func() checkstats.Snapshot,
	globalHCProvider func() checkstats.GlobalHealthCheckSnapshot,
	cleanupProvider func() *checkstats.CleanupMetrics,
) *MetricsHandler {
	return &MetricsHandler{
		logger:           log,
		geoProvider:      geoProvider,
		hcProvider:       hcProvider,
		globalHCProvider: globalHCProvider,
		cleanupProvider:  cleanupProvider,
	}
}

// GeoMetrics is the geo section of the system metrics API (1:1 with the
// GeoIP batch-enrichment snapshot; see feature 03).
type GeoMetrics struct {
	Provider             string  `json:"provider"`
	QueuePending         int     `json:"queue_pending"`
	QueuedInMemory       int     `json:"queued_in_memory"`
	BatchRequestsLastMin int     `json:"batch_requests_last_minute"`
	BatchRequestsLimit   int     `json:"batch_requests_limit"`
	UsagePercent1m       float64 `json:"usage_percent_1m"`
	IPsUpdatedLast10m    int     `json:"ips_updated_last_10m"`
}

// SystemMetrics represents system resource metrics
type SystemMetrics struct {
	Memory  MemoryMetrics  `json:"memory"`
	CPU     CPUMetrics     `json:"cpu"`
	Disk    DiskMetrics    `json:"disk"`
	Runtime RuntimeMetrics `json:"runtime"`
	// Geo is the GeoIP batch-enrichment pipeline (feature 03). Omitted when
	// the geo provider is not wired.
	Geo               *GeoMetrics                           `json:"geo,omitempty"`
	HealthCheck       *checkstats.Snapshot                  `json:"health_check,omitempty"`
	GlobalHealthCheck *checkstats.GlobalHealthCheckSnapshot `json:"global_health_check,omitempty"`
	Cleanup           *checkstats.CleanupMetrics            `json:"cleanup,omitempty"`
}

// MemoryMetrics represents memory usage metrics
type MemoryMetrics struct {
	Total      uint64  `json:"total"`
	Used       uint64  `json:"used"`
	Available  uint64  `json:"available"`
	Percentage float64 `json:"percentage"`
}

// CPUMetrics represents CPU usage metrics
type CPUMetrics struct {
	Percentage float64 `json:"percentage"`
	Cores      int     `json:"cores"`
}

// DiskMetrics represents disk usage metrics
type DiskMetrics struct {
	Total      uint64  `json:"total"`
	Used       uint64  `json:"used"`
	Free       uint64  `json:"free"`
	Percentage float64 `json:"percentage"`
}

// RuntimeMetrics represents Go runtime metrics
type RuntimeMetrics struct {
	Goroutines   int    `json:"goroutines"`
	Threads      int    `json:"threads"`
	GCPauseCount uint32 `json:"gc_pause_count"`
	MemAlloc     uint64 `json:"mem_alloc"`
	MemSys       uint64 `json:"mem_sys"`
}

// GetSystemMetrics retrieves current system metrics
//
//	@Summary		System metrics
//	@Description	Get current system resource metrics (CPU, memory, disk, runtime) plus optional background-pipeline sections (health_check, global_health_check, geo, cleanup)
//	@Tags			metrics
//	@Produce		json
//	@Success		200	{object}	SystemMetrics	"System metrics"
//	@Router			/metrics/system [get]
func (h *MetricsHandler) GetSystemMetrics(w http.ResponseWriter, r *http.Request) {
	metrics := h.collectSystemMetrics()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(metrics)
}

// collectSystemMetrics collects all system metrics
func (h *MetricsHandler) collectSystemMetrics() *SystemMetrics {
	metrics := &SystemMetrics{}

	// Memory metrics
	vmStat, err := mem.VirtualMemory()
	if err != nil {
		// If memory stats fail, log warning and use zeros
		h.logger.Warn("failed to get memory stats", "error", err)
		metrics.Memory = MemoryMetrics{
			Total:      0,
			Used:       0,
			Available:  0,
			Percentage: 0,
		}
	} else {
		metrics.Memory = MemoryMetrics{
			Total:      vmStat.Total,
			Used:       vmStat.Used,
			Available:  vmStat.Available,
			Percentage: vmStat.UsedPercent,
		}
	}

	// CPU metrics
	// Use 100ms interval for more reliable CPU percentage measurement
	cpuPercentages, err := cpu.Percent(100*time.Millisecond, false)
	if err != nil {
		// If CPU percentage fails, just set to 0 and log warning
		h.logger.Warn("failed to get CPU percentage", "error", err)
		cpuPercentages = []float64{0.0}
	}
	cpuPercent := 0.0
	if len(cpuPercentages) > 0 {
		cpuPercent = cpuPercentages[0]
	}
	cpuCount, err := cpu.Counts(true)
	if err != nil {
		h.logger.Warn("failed to get CPU count", "error", err)
		cpuCount = runtime.NumCPU() // Fallback to runtime package
	}
	metrics.CPU = CPUMetrics{
		Percentage: cpuPercent,
		Cores:      cpuCount,
	}

	// Disk metrics (root partition)
	diskStat, err := disk.Usage("/")
	if err != nil {
		// If disk stats fail, log warning and use zeros
		h.logger.Warn("failed to get disk usage", "error", err)
		metrics.Disk = DiskMetrics{
			Total:      0,
			Used:       0,
			Free:       0,
			Percentage: 0,
		}
	} else {
		metrics.Disk = DiskMetrics{
			Total:      diskStat.Total,
			Used:       diskStat.Used,
			Free:       diskStat.Free,
			Percentage: diskStat.UsedPercent,
		}
	}

	// Runtime metrics
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	metrics.Runtime = RuntimeMetrics{
		Goroutines:   runtime.NumGoroutine(),
		Threads:      runtime.GOMAXPROCS(0),
		GCPauseCount: m.NumGC,
		MemAlloc:     m.Alloc,
		MemSys:       m.Sys,
	}

	// GeoIP batch-enrichment pipeline metrics (feature 03).
	if h.geoProvider != nil {
		metrics.Geo = h.geoProvider()
	}
	// Health-check metrics (rolling window + global orphan scheduler snapshot).
	if h.hcProvider != nil {
		hc := h.hcProvider()
		metrics.HealthCheck = &hc
	}
	if h.globalHCProvider != nil {
		globalHC := h.globalHCProvider()
		metrics.GlobalHealthCheck = &globalHC
	}
	if h.cleanupProvider != nil {
		metrics.Cleanup = h.cleanupProvider()
	}

	return metrics
}
