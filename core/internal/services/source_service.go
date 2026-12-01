package services

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/alpkeskin/rota/core/pkg/safeworker"
)

// parsedProxy holds the extracted fields from a single proxy list line.
type parsedProxy struct {
	address  string  // host:port
	protocol string  // http|https|socks4|socks4a|socks5 — empty means "use source default"
	username *string // nil if not present
	password *string // nil if not present
}

// Supported formats (auth is always optional):
//
//	host:port
//	host:port:user:pass
//	host:port:meta      (trailing segment ignored, e.g. ip:port:country)
//	user:pass@host:port
//	protocol://host:port
//	protocol://host:port:user:pass
//	protocol://user:pass@host:port
func parseProxyLine(line string) (parsedProxy, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return parsedProxy{}, false
	}

	var proto string
	var user, pass *string

	// ── 1. Strip protocol scheme if present ──────────────────────────────
	if idx := strings.Index(line, "://"); idx != -1 {
		scheme := strings.ToLower(line[:idx])
		switch scheme {
		case "http", "https", "socks4", "socks4a", "socks5":
			proto = scheme
		default:
			// Unknown scheme — treat whole thing as address and hope for the best
		}
		line = line[idx+3:]
	}

	// ── 1.5 host:port:user:pass — colon-separated creds ──────────────────
	// Disambiguated by validating the port: only triggers when the segment
	// between the first two ':' parses as a 1–65535 integer. Skipped for
	// inputs containing '@' (handled by step 2) and bracketed IPv6 hosts.
	if !strings.ContainsRune(line, '@') && !strings.HasPrefix(line, "[") {
		if i1 := strings.IndexByte(line, ':'); i1 > 0 {
			rest := line[i1+1:]
			if i2 := strings.IndexByte(rest, ':'); i2 > 0 {
				portStr := rest[:i2]
				host := line[:i1]

				if port, err := strconv.Atoi(portStr); err == nil && port >= 1 && port <= 65535 && isValidProxyHost(host) {
					tail := rest[i2+1:]
					if iu := strings.IndexByte(tail, ':'); iu > 0 {
						u := tail[:iu]
						p := tail[iu+1:]

						return parsedProxy{
							address:  host + ":" + portStr,
							protocol: proto,
							username: &u,
							password: &p,
						}, true
					}
					// No second ':' in tail → 3-segment form host:port:meta
					// (e.g. ip:port:country from public lists). The trailing
					// segment is metadata, not part of the address.
					return parsedProxy{
						address:  host + ":" + portStr,
						protocol: proto,
					}, true
				}
			}
		}
	}

	// ── 2. Try url.Parse for user:pass@host:port ─────────────────────────
	// Wrap with a fake scheme so url.Parse handles the userinfo correctly.
	parsed, err := url.Parse("x://" + line)
	if err == nil && parsed.Host != "" {
		if ui := parsed.User; ui != nil {
			u := ui.Username()
			if u != "" {
				user = &u
			}
			if p, ok := ui.Password(); ok && p != "" {
				pass = &p
			}
		}

		host := parsed.Host
		// url.Parse puts host:port in Host
		if !strings.Contains(host, ":") {
			return parsedProxy{}, false // no port — unusable
		}

		return parsedProxy{
			address:  host,
			protocol: proto,
			username: user,
			password: pass,
		}, true
	}

	// ── 3. Fallback: bare host:port (no userinfo) ─────────────────────────
	if strings.Contains(line, ":") {
		return parsedProxy{address: line, protocol: proto}, true
	}

	return parsedProxy{}, false
}

// isValidProxyHost reports whether s looks like a usable proxy host:
// a non-empty IPv4/IPv6 literal or a hostname-shaped token (letters,
// digits, dots, hyphens — no spaces or URL metacharacters).
func isValidProxyHost(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\r\n/?#@") {
		return false
	}

	if net.ParseIP(s) != nil {
		return true
	}

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '.', r == '_':
		default:
			return false
		}
	}

	return true
}

// ProxyTester is the subset of HealthChecker used by SourceService.
type ProxyTester interface {
	CheckAllProxies(ctx context.Context) ([]models.ProxyTestResult, error)
}

// SourceService fetches proxy lists from remote URLs and imports them into the DB.
type SourceService struct {
	sourceRepo *repository.SourceRepository
	proxyRepo  *repository.ProxyRepository
	poolRepo   *repository.PoolRepository
	geoSvc     *GeoIPService
	tester     ProxyTester // optional: auto health-check after import
	logger     *logger.Logger
	client     *http.Client

	mu       sync.Mutex
	fetching bool // guarded by mu: true while a fetchDueSources batch is running
	stopCh   chan struct{}
}

// NewSourceService creates a new SourceService.
func NewSourceService(
	sourceRepo *repository.SourceRepository,
	proxyRepo *repository.ProxyRepository,
	poolRepo *repository.PoolRepository,
	geoSvc *GeoIPService,
	log *logger.Logger,
) *SourceService {
	return &SourceService{
		sourceRepo: sourceRepo,
		proxyRepo:  proxyRepo,
		poolRepo:   poolRepo,
		geoSvc:     geoSvc,
		logger:     log,
		client:     &http.Client{Timeout: 30 * time.Second},
		stopCh:     make(chan struct{}),
	}
}

// SetHealthChecker sets the proxy tester for auto health checks after import.
func (s *SourceService) SetHealthChecker(t ProxyTester) {
	s.tester = t
}

// Start runs a background goroutine that checks for due sources every minute.
func (s *SourceService) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		s.logger.Info("source service started")
		for {
			select {
			case <-ticker.C:
				safeworker.Call(s.logger, "source_fetch", func() {
					s.fetchDueSources(ctx)
				})
			case <-ctx.Done():
				s.logger.Info("source service stopped")
				return
			}
		}
	}()
}

// FetchNow fetches a single source immediately (called from API handler).
func (s *SourceService) FetchNow(ctx context.Context, sourceID int) (*models.ProxySource, int, error) {
	src, err := s.sourceRepo.GetByID(ctx, sourceID)
	if err != nil || src == nil {
		return nil, 0, fmt.Errorf("source not found: %w", err)
	}
	imported, total, fetchErr := s.fetchAndImport(ctx, src)
	_ = s.sourceRepo.UpdateFetchResult(ctx, src.ID, imported, total, fetchErr)
	if fetchErr != nil {
		return src, 0, fetchErr
	}
	updated, _ := s.sourceRepo.GetByID(ctx, src.ID)
	return updated, imported, nil
}

// fetchDueSources finds all sources that are overdue and fetches them.
func (s *SourceService) fetchDueSources(ctx context.Context) {
	// Only guard the shared "am I already fetching?" flag with the mutex — never
	// hold it across the network fetch/import loop below (which can take minutes).
	s.mu.Lock()
	if s.fetching {
		s.mu.Unlock()
		return
	}
	s.fetching = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.fetching = false
		s.mu.Unlock()
	}()

	sources, err := s.sourceRepo.GetDueForFetch(ctx)
	if err != nil {
		s.logger.Error("failed to get due sources", "error", err)
		return
	}
	for _, src := range sources {
		srcCopy := src
		imported, total, fetchErr := s.fetchAndImport(ctx, &srcCopy)
		if updateErr := s.sourceRepo.UpdateFetchResult(ctx, src.ID, imported, total, fetchErr); updateErr != nil {
			s.logger.Error("failed to update source fetch result", "source_id", src.ID, "error", updateErr)
		}
		if fetchErr != nil {
			s.logger.Error("failed to fetch source", "source_id", src.ID, "url", src.URL, "error", fetchErr)
		} else {
			s.logger.Info("fetched source",
				"source_id", src.ID, "name", src.Name,
				"imported", imported, "total", total)
		}
	}

	// After all sources are fetched, re-sync all auto_sync pools
	go s.syncAllPools(ctx)
}

// syncAllPools re-syncs all auto_sync pools — called after a fetch batch completes
func (s *SourceService) syncAllPools(ctx context.Context) {
	synced, err := s.poolRepo.SyncAllAutoSyncPools(ctx)
	if err != nil {
		s.logger.Error("auto pool sync after fetch failed", "error", err)
	} else if synced > 0 {
		s.logger.Info("auto-synced pools after fetch", "pools", synced)
	}
}

// fetchAndImport downloads the list, parses it, and upserts proxies.
// Returns (imported, total, err):
//   - imported = number of NEW proxies created this fetch
//   - total    = total number of parseable proxy lines returned by the source
func (s *SourceService) fetchAndImport(ctx context.Context, src *models.ProxySource) (int, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to build request: %w", err)
	}
	req.Header.Set("User-Agent", "Rota-SourceFetcher/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		return 0, 0, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("unexpected HTTP %d from %s", resp.StatusCode, src.URL)
	}

	parsed, err := parseProxyList(resp.Body)
	if err != nil {
		return 0, 0, fmt.Errorf("parse failed: %w", err)
	}
	total := len(parsed)
	if total == 0 {
		return 0, 0, nil
	}

	// Build upsert requests — protocol from line takes priority over source default
	requests := make([]models.CreateProxyRequest, 0, total)
	addresses := make([]string, 0, total)
	for _, p := range parsed {
		proto := src.Protocol
		if p.protocol != "" {
			proto = p.protocol
		}
		requests = append(requests, models.CreateProxyRequest{
			Address:  p.address,
			Protocol: proto,
			Username: p.username,
			Password: p.password,
			SourceID: &src.ID,
		})
		addresses = append(addresses, p.address)
	}

	created, _ := s.bulkUpsert(ctx, requests)

	// Stamp every address present in this fetch as "last seen now" so the
	// soft-cleanup cron knows they're still live.
	if err := s.sourceRepo.MarkSeen(ctx, src.ID, addresses); err != nil {
		s.logger.Warn("failed to mark proxies as seen", "source_id", src.ID, "error", err)
	}

	// Per-source soft cleanup: delete proxies that have been absent from this
	// source's fetch output for longer than cleanup_days.
	if src.CleanupEnabled && src.CleanupDays > 0 {
		deleted, err := s.sourceRepo.DeleteStaleForSource(ctx, src.ID, src.CleanupDays)
		if err != nil {
			s.logger.Warn("source cleanup failed", "source_id", src.ID, "error", err)
		} else if deleted > 0 {
			s.logger.Info("source cleanup removed stale proxies",
				"source_id", src.ID, "deleted", deleted, "threshold_days", src.CleanupDays)
		}
	}

	// Enrich geo data in the background
	go s.enrichGeo(context.Background(), addresses)

	return created, total, nil
}

// bulkUpsert upserts proxies. Returns (created, failed).
// Uses Upsert so that username/password from the list update existing entries.
func (s *SourceService) bulkUpsert(ctx context.Context, proxies []models.CreateProxyRequest) (int, int) {
	created := 0
	failed := 0
	for _, req := range proxies {
		_, status, err := s.proxyRepo.Upsert(ctx, req)
		if err != nil {
			failed++
		} else if status == "created" {
			created++
		}
		// "updated" counts neither as created nor failed — it's an update
	}
	return created, failed
}

// enrichGeo fetches geo data for the given addresses and updates the DB.
func (s *SourceService) enrichGeo(ctx context.Context, addresses []string) {
	if len(addresses) == 0 {
		return
	}
	geos := s.geoSvc.EnrichProxies(ctx, addresses)
	if len(geos) == 0 {
		return
	}

	for addr, geo := range geos {
		if _, err := s.proxyRepo.GetDB().Pool.Exec(ctx, `
			UPDATE proxies SET
				country_code   = $1,
				country_name   = $2,
				region_name    = $3,
				city_name      = $4,
				latitude       = $5,
				longitude      = $6,
				isp            = $7,
				geo_updated_at = NOW()
			WHERE address = $8
		`, geo.CountryCode, geo.CountryName, geo.RegionName, geo.CityName,
			geo.Latitude, geo.Longitude, geo.ISP, addr,
		); err != nil {
			s.logger.Warn("failed to update geo for proxy", "address", addr, "error", err)
		}
	}
}

// EnrichAll re-runs geo enrichment for all proxies that have no geo data yet.
func (s *SourceService) EnrichAll(ctx context.Context) (int, error) {
	rows, err := s.proxyRepo.GetDB().Pool.Query(ctx,
		`SELECT address FROM proxies WHERE country_code IS NULL LIMIT 500`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var addresses []string
	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			continue
		}
		addresses = append(addresses, addr)
	}
	rows.Close()

	if len(addresses) == 0 {
		return 0, nil
	}

	geos := s.geoSvc.EnrichProxies(ctx, addresses)
	for addr, geo := range geos {
		if _, err := s.proxyRepo.GetDB().Pool.Exec(ctx, `
			UPDATE proxies SET
				country_code   = $1,
				country_name   = $2,
				region_name    = $3,
				city_name      = $4,
				latitude       = $5,
				longitude      = $6,
				isp            = $7,
				geo_updated_at = NOW()
			WHERE address = $8
		`, geo.CountryCode, geo.CountryName, geo.RegionName, geo.CityName,
			geo.Latitude, geo.Longitude, geo.ISP, addr); err != nil {
			s.logger.Warn("failed to update geo for proxy (EnrichAll)", "address", addr, "error", err)
		}
	}

	// Re-sync pools now that geo data has changed
	go s.syncAllPools(context.Background())

	return len(geos), nil
}

// Bounds on how much we're willing to read from a single (possibly hostile)
// proxy source, and how long one line may be.
const (
	maxSourceBytes = 32 << 20 // 32 MiB total per source response
	maxLineBytes   = 1 << 20  // 1 MiB per line (bufio default is 64 KiB)
)

// parseProxyList parses a proxy list file, one entry per line.
// Returns a slice of parsedProxy; invalid lines are silently skipped.
// The reader is bounded with an io.LimitReader so an oversized/hostile source
// can't blow up memory, and the scanner buffer is raised so a single long line
// doesn't trip bufio.ErrTooLong and fail the whole fetch.
func parseProxyList(r io.Reader) ([]parsedProxy, error) {
	var proxies []parsedProxy
	scanner := bufio.NewScanner(io.LimitReader(r, maxSourceBytes))
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		if p, ok := parseProxyLine(scanner.Text()); ok {
			proxies = append(proxies, p)
		}
	}
	return proxies, scanner.Err()
}
