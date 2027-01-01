package proxy

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// userChainKey is the context key that carries the resolved *PoolChain.
type userChainKey struct{}

type targetKey struct{}

// TargetContextKey holds the providers.Target parsed from the proxy username.
var TargetContextKey = targetKey{}

// TargetFrom returns the request's target, or a zero Target.
func TargetFrom(ctx context.Context) providers.Target {
	t, _ := ctx.Value(TargetContextKey).(providers.Target)
	return t
}

// UserChainContextKey is exported for use in the handler.
var UserChainContextKey = userChainKey{}

// userEntry caches a resolved PoolChain and a digest of the password bcrypt
// accepted, so bcrypt only runs on first auth or after TTL expiry.
type userEntry struct {
	chain     *PoolChain
	expiresAt time.Time
	pwDigest  [32]byte // sha256 of the verified password; never stored outside memory
}

// UserAuthMiddleware resolves Proxy-Authorization credentials against proxy_users.
// When a matching enabled user is found it attaches a *PoolChain to the request context.
// If user-based auth is not configured (no proxy_users) and the legacy single-user
// auth is enabled, it falls through to the original AuthMiddleware behaviour.
type UserAuthMiddleware struct {
	userRepo    *repository.UserRepository
	poolRepo    *repository.PoolRepository
	db          *database.DB
	logger      *logger.Logger
	rotSettings *models.RotationSettings

	// legacy fallback (original single-user auth)
	legacy *AuthMiddleware

	// cache: username -> userEntry (TTL 60s)
	mu    sync.RWMutex
	cache map[string]userEntry

	// usersConfigured caches whether any proxy_users exist (TTL 30s). Used by the
	// no-credentials path to decide whether an unauthenticated request may pass.
	usersConfigured   bool
	usersCheckedUntil time.Time

	limits *userLimiter // requests_per_minute per user

	// selectors: pool id -> the selector every chain on that pool shares, so
	// a pool is read once per refresh rather than once per user.
	selMu     sync.Mutex
	selectors map[int]*PoolSelector
}

// NewUserAuthMiddleware creates the middleware.
func NewUserAuthMiddleware(
	userRepo *repository.UserRepository,
	poolRepo *repository.PoolRepository,
	db *database.DB,
	legacy *AuthMiddleware,
	rotSettings *models.RotationSettings,
	log *logger.Logger,
) *UserAuthMiddleware {
	m := &UserAuthMiddleware{
		userRepo:    userRepo,
		poolRepo:    poolRepo,
		db:          db,
		legacy:      legacy,
		rotSettings: rotSettings,
		logger:      log,
		cache:       make(map[string]userEntry),
		selectors:   make(map[int]*PoolSelector),
		limits:      newUserLimiter(),
	}
	// background goroutine: refresh all cached chains every 30s
	go m.refreshLoop()
	return m
}

// HandleRequest is called for every HTTP proxy request.
// It reads Proxy-Authorization, looks up the user, builds a PoolChain and stores
// it in the request context so the handler can use it.
func (m *UserAuthMiddleware) HandleRequest(req *http.Request) (*http.Request, *http.Response) {
	username, password, ok := parseProxyAuth(req)
	if !ok {
		// No credentials provided. Delegate to legacy single-user auth if enabled.
		if m.legacy != nil && m.legacy.IsEnabled() {
			if _, resp := m.legacy.HandleRequest(req); resp != nil {
				// Legacy is enabled and demands authentication → 407.
				return req, resp
			}
		}
		// Legacy is disabled (or absent). If proxy_users are configured, an
		// unauthenticated request must NOT be allowed through — otherwise this
		// would be an auth bypass (AUD-1). Only a fully-unconfigured proxy (no
		// legacy auth, no proxy_users) stays open.
		if m.hasProxyUsers(req.Context()) {
			return req, unauthorized()
		}
		return req, nil
	}

	chain, target, err := m.resolveTarget(req.Context(), username, password)
	var bad *providers.TargetSyntaxError
	if errors.As(err, &bad) {
		return req, badRequest(bad.Error())
	}
	if err != nil {
		m.logger.Warn("user auth failed", "username", username, "err", err)
		// Credentials were supplied but didn't match a proxy_user. Fall back to
		// legacy single-user auth ONLY when it is actually enforcing (AUD-1):
		// if legacy is disabled we must reject, never allow through.
		if m.legacy != nil && m.legacy.IsEnabled() {
			// Legacy auth passed with these same credentials → allow without pool chain.
			if _, resp := m.legacy.HandleRequest(req); resp == nil {
				return req, nil
			}
		}
		// The check could not run (database down): a 407 would tell a valid
		// client that its password is wrong.
		if !errors.Is(err, repository.ErrBadCredentials) {
			return req, textResponse(http.StatusServiceUnavailable, "could not check credentials, try again")
		}
		// No valid auth path for these credentials → reject.
		return req, unauthorized()
	}

	if ok, retry := m.limits.allow(chain.user, chain.rpm, time.Now()); !ok {
		return req, tooManyForUser(chain.rpm, retry)
	}

	// Attach chain to context and strip the Proxy-Authorization header
	newCtx := context.WithValue(req.Context(), UserChainContextKey, chain)
	if !target.IsZero() {
		newCtx = context.WithValue(newCtx, TargetContextKey, target)
	}
	req = req.WithContext(newCtx)
	req.Header.Del("Proxy-Authorization")
	return req, nil
}

// HandleConnect is the same but for HTTPS CONNECT.
func (m *UserAuthMiddleware) HandleConnect(req *http.Request) (*http.Request, *http.Response) {
	return m.HandleRequest(req)
}

// resolveTarget authenticates a proxy-auth username that may carry a target
// ("alice-country-us-session-a1"). The base user is tried first so targeted
// requests hit the per-user cache; the full string is tried next, so users
// named before v3 (e.g. "old-city-x") keep working. The error is a
// *providers.TargetSyntaxError only when the target is malformed and no user
// has that exact name.
func (m *UserAuthMiddleware) resolveTarget(ctx context.Context, username, password string) (*PoolChain, providers.Target, error) {
	base, t, perr := providers.ParseTargetUsername(username)
	if base == username && perr == nil {
		chain, err := m.resolve(ctx, username, password)
		return chain, providers.Target{}, err
	}
	if perr == nil {
		chain, err := m.resolve(ctx, base, password)
		if err == nil {
			return chain, t, nil
		}
		if !errors.Is(err, repository.ErrBadCredentials) {
			return nil, providers.Target{}, err
		}
	}
	chain, err := m.resolve(ctx, username, password)
	if err == nil {
		return chain, providers.Target{}, nil
	}
	if perr != nil && errors.Is(err, repository.ErrBadCredentials) {
		return nil, providers.Target{}, perr
	}
	return nil, providers.Target{}, err
}

// resolve authenticates the user and returns a warm PoolChain.
// bcrypt is only called on first auth or after the cache TTL expires (60s);
// cache hits compare a sha256 digest in constant time.
func (m *UserAuthMiddleware) resolve(ctx context.Context, username, password string) (*PoolChain, error) {
	now := time.Now()

	// ── Fast path: cache hit within TTL ──────────────────────────────────
	m.mu.RLock()
	entry, hit := m.cache[username]
	m.mu.RUnlock()

	if hit && now.Before(entry.expiresAt) {
		digest := sha256.Sum256([]byte(password))
		if subtle.ConstantTimeCompare(digest[:], entry.pwDigest[:]) != 1 {
			return nil, repository.ErrBadCredentials
		}
		return entry.chain, nil
	}

	// ── Slow path: full DB lookup + bcrypt (runs at most once per 60s per user) ──
	user, err := m.userRepo.Authenticate(ctx, username, password)
	if err != nil {
		return nil, err
	}

	chain, err := m.buildChain(ctx, user)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.cache[username] = userEntry{
		chain:     chain,
		expiresAt: now.Add(60 * time.Second),
		pwDigest:  sha256.Sum256([]byte(password)),
	}
	m.mu.Unlock()

	return chain, nil
}

// buildChain constructs an ordered PoolChain for a user: [mainPool, ...fallbackPools].
func (m *UserAuthMiddleware) buildChain(ctx context.Context, user *models.ProxyUser) (*PoolChain, error) {
	var pools []models.ProxyPool

	// Main pool
	if user.MainPoolID != nil {
		p, err := m.poolRepo.GetByID(ctx, *user.MainPoolID)
		if err != nil {
			return nil, err
		}
		if p != nil {
			pools = append(pools, *p)
		}
	}

	// Fallback pools in order
	for _, fbID := range user.FallbackPoolIDs {
		p, err := m.poolRepo.GetByID(ctx, fbID)
		if err != nil || p == nil {
			continue
		}
		pools = append(pools, *p)
	}

	// GetByID does not load filters; without this a protocol filter set on a
	// manual-membership pool would never reach the selector at request time
	// (manual pools are not rebuilt by sync).
	refs := make([]*models.ProxyPool, len(pools))
	for i := range pools {
		refs[i] = &pools[i]
	}
	if err := m.poolRepo.LoadFilters(ctx, refs); err != nil {
		return nil, err
	}

	maxRetry := user.MaxRetries
	if maxRetry <= 0 {
		maxRetry = 5
	}

	selectors := make([]*PoolSelector, 0, len(pools))
	for _, p := range pools {
		sel := m.sharedSelector(p)
		if err := sel.ensureFresh(ctx); err != nil {
			m.logger.Warn("pool selector refresh failed", "pool_id", p.ID, "error", err)
		}
		selectors = append(selectors, sel)
	}
	chain := newPoolChain(selectors, maxRetry, user.ID, m.logger)
	chain.user, chain.rpm = user.Username, user.RequestsPerMinute
	return chain, nil
}

// sharedSelector returns the selector for pool p, shared by all chains. A
// pool whose rotation settings changed gets a new one (chains built before
// keep the old one until their cache entry expires).
func (m *UserAuthMiddleware) sharedSelector(p models.ProxyPool) *PoolSelector {
	m.selMu.Lock()
	defer m.selMu.Unlock()
	if s, ok := m.selectors[p.ID]; ok && s.sameSettings(p) {
		return s
	}
	s := NewPoolSelector(m.db, p)
	m.selectors[p.ID] = s
	return s
}

// hasProxyUsers reports whether any proxy_users are configured, with a 30s TTL
// cache so the no-credentials hot path doesn't hit the DB on every request.
func (m *UserAuthMiddleware) hasProxyUsers(ctx context.Context) bool {
	m.mu.RLock()
	fresh := time.Now().Before(m.usersCheckedUntil)
	cached := m.usersConfigured
	m.mu.RUnlock()
	if fresh {
		return cached
	}

	users, err := m.userRepo.List(ctx)
	if err != nil {
		// On error keep the last known value (fail toward the previous decision).
		return cached
	}
	has := len(users) > 0

	m.mu.Lock()
	m.usersConfigured = has
	m.usersCheckedUntil = time.Now().Add(30 * time.Second)
	m.mu.Unlock()
	return has
}

// refreshLoop periodically refreshes cached chains that are still live and evicts
// entries whose TTL has expired so the cache can't grow unbounded (AUD-19).
func (m *UserAuthMiddleware) refreshLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		now := time.Now()

		// Snapshot live (non-expired) entries; collect expired usernames for eviction.
		m.mu.RLock()
		live := make([]userEntry, 0, len(m.cache))
		var expired []string
		for k, v := range m.cache {
			if now.After(v.expiresAt) {
				expired = append(expired, k)
				continue
			}
			live = append(live, v)
		}
		m.mu.RUnlock()

		// Evict expired entries.
		if len(expired) > 0 {
			m.mu.Lock()
			for _, k := range expired {
				// Re-check under the write lock in case it was refreshed since the snapshot.
				if e, ok := m.cache[k]; ok && now.After(e.expiresAt) {
					delete(m.cache, k)
				}
			}
			m.mu.Unlock()
		}

		// Refresh pools still in use so new proxies become available.
		m.refreshSelectors(ctx, live)
		cancel()
	}
}

// refreshLive refreshes the selectors of every unexpired cached chain once and
// returns how many it refreshed.
func (m *UserAuthMiddleware) refreshLive(ctx context.Context) int {
	now := time.Now()
	m.mu.RLock()
	live := make([]userEntry, 0, len(m.cache))
	for _, v := range m.cache {
		if now.Before(v.expiresAt) {
			live = append(live, v)
		}
	}
	m.mu.RUnlock()
	return m.refreshSelectors(ctx, live)
}

// refreshSelectors refreshes each selector used by entries once, however many
// chains share it, and returns how many it refreshed.
func (m *UserAuthMiddleware) refreshSelectors(ctx context.Context, entries []userEntry) int {
	seen := map[*PoolSelector]bool{}
	for _, e := range entries {
		for _, sel := range e.chain.selectors {
			if seen[sel] {
				continue
			}
			seen[sel] = true
			if err := sel.Refresh(ctx); err != nil {
				m.logger.Warn("pool selector refresh failed", "pool_id", sel.poolID, "error", err)
			}
		}
	}
	return len(seen)
}

// InvalidateUser removes a user's cached chain (call after user is updated/deleted).
func (m *UserAuthMiddleware) InvalidateUser(username string) {
	m.mu.Lock()
	delete(m.cache, username)
	m.mu.Unlock()
}

// parseProxyAuth extracts username+password from the Proxy-Authorization header.
func parseProxyAuth(req *http.Request) (string, string, bool) {
	auth := req.Header.Get("Proxy-Authorization")
	if auth == "" {
		return "", "", false
	}
	if !strings.HasPrefix(auth, "Basic ") {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic "))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(decoded), ":", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// badRequest builds a plain-text 400, for a malformed target in the proxy
// username (not 407, so clients don't retry with credentials).
func badRequest(msg string) *http.Response { return textResponse(http.StatusBadRequest, msg) }

func textResponse(code int, msg string) *http.Response {
	resp := &http.Response{
		StatusCode: code,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(msg + "\n")),
	}
	resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	return resp
}

// unauthorized builds a 407 response (standalone, no receiver needed).
func unauthorized() *http.Response {
	resp := &http.Response{
		StatusCode: http.StatusProxyAuthRequired,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
	}
	resp.Header.Set("Proxy-Authenticate", `Basic realm="Rota Proxy"`)
	return resp
}
