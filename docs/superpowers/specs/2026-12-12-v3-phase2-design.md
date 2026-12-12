# Rota v3.0.0 Phase 2: deep sponsor integrations

Parent spec: `docs/superpowers/specs/2026-12-12-v3-platform-design.md`
(Phase 2 section). Branch: `release/v3`. Ships inside `v3.0.0`, no separate
release.

## Intent

Phase 1 made providers self-describing. Phase 2 makes a connected provider
*used to the full* inside Rota, so a provider gets a concrete answer to "what
do my customers get by connecting me to Rota?":

- clients pick the residential exit (country, city, sticky session) through
  Rota, in one provider-neutral syntax;
- the admin sees the provider balance next to the source and is warned before
  it runs out;
- a dashboard page shows every integration, sponsors first, one click to
  connect.

Byteful is the only provider today; every capability is an optional provider
interface, so the next provider plugs in the same way.

## Decisions (made by the user, 2026-12-12)

| Topic | Decision |
|---|---|
| Who picks the target | Pool default **and** client per request; the client overrides the pool field by field. |
| Client syntax | Rota's own, provider-neutral: `<user>-country-us-city-london-session-abc-ttl-30m`. Rota maps it per provider. |
| Target fields in v3 | country, city, session, ttl. (state, asn: later.) |
| Target not supported by the picked proxy | Select only targeting-capable proxies; if none, fail with a clear error. Never silently ignore. |
| HTTP keep-alive for targeted usernames | Bounded cache (about 1000 transports, least recently used evicted). |
| Balance display | Source row + low-balance alert. |
| Low-balance alert destination | A per-source alert rule (threshold + webhook + cooldown), same sender as pool alerts. |
| Pool default target form | Country + city + session mode (rotating, or sticky for N minutes). |
| Integrations catalog | A separate dashboard page. |
| Partner metrics | UTM-tagged links only. Rota sends no data anywhere. |

## Goals

1. Targeted residential traffic through Rota, with the same client syntax for
   every provider.
2. Provider balance visible and alerted on, without leaving Rota.
3. An Integrations page that works as the providers' showcase.
4. Adding a provider with these capabilities stays "one Go file + one SVG".

## Non-goals

- state, ASN, OS, smartpath, `list_mode` targeting (keywords `state`, `asn`
  are reserved so they can be added without breaking users).
- Targeting on the global (no-credentials) rotation path: it has no username
  to carry parameters.
- Buying or topping up from Rota.
- Any telemetry, phone-home, or partner reporting.
- Passing provider-native syntax through (`_c_us`): clients use Rota's syntax.

## Anti-goals (failure even if it works)

- A client asks for `country-us` and silently gets another country.
- Memory grows with the number of distinct session ids.
- An existing proxy user can no longer log in after the upgrade.
- Rota contacts any server other than the provider APIs the admin configured.
- Provider credentials or full upstream usernames appear in API responses.

## Constraints

- Layers: handler → service → repository → db. Schema only via
  `core/internal/database/migrations.go`. Keep `dashboard/lib/types.ts` in sync.
- `core/docs/swagger.json` is edited by hand (never `swag init`).
- Dashboard follows ADR-0003 and the antislop rules (no em dash in UI copy,
  WCAG AA, states for empty/loading/error).
- Must work on plain PostgreSQL 14+ and with TimescaleDB.
- Byteful API: 20 requests/second per customer, shared across keys; 429 →
  exponential backoff (already in `byteful.get`).

## Approaches considered (targeting)

1. **Rewrite the upstream username per request (chosen).** The provider maps
   a neutral `Target` to its username form; the engine applies it on the
   picked gateway proxy. Sessions are unbounded strings, so nothing is stored
   per target.
2. **One proxy row per target** (add `username` to `UNIQUE(address, protocol)`).
   Rejected: countries × cities is large, sessions are unbounded, and every row
   would need health checks.
3. **Pass provider-native syntax through.** Rejected by the user: ties client
   code to one provider.

## Design

### 1. Target model and client syntax

```go
// core/internal/providers (shared by engine and providers)
type Target struct {
    Country string        // ISO 3166-1 alpha-2, lower case
    City    string        // provider city alias, lower case, [a-z0-9_]
    Session string        // [A-Za-z0-9]{1,64}
    TTL     time.Duration // 0 = provider default; only with Session
}
func (t Target) IsZero() bool
```

Client username grammar (the part before `:` in `user:pass@rota:8000`):

```
<base>(-<key>-<value>)*      key ∈ {country, city, session, ttl}
                             reserved, rejected for now: state, asn
```

- Parsing: first try the whole string as a proxy-user name (exact match keeps
  every existing user working). Otherwise split at the first `-<key>-` where
  key is a known or reserved keyword; the left side is the base username.
- Values: country `[a-z]{2}` (case-insensitive input); city `[a-z0-9_]+`;
  session `[A-Za-z0-9]{1,64}`; ttl `<n>m|<n>h` in 1m..24h. A key may appear
  once. `ttl` without `session` and `city` without `country` are errors.
- New rule for proxy-user names (create and rename only): a name may not
  contain `-country-`, `-city-`, `-session-`, `-ttl-`, `-state-`, `-asn-`.
  Existing names are not touched; such a user keeps working by exact match
  but cannot use targeting. Return 400 with the reason.
- Bad syntax or values: respond `400 Bad Request` with a plain-text body
  naming the parameter (not 407, so clients don't retry with credentials).

### 2. Pool default target

New nullable columns on `proxy_pools` (migration):
`target_country`, `target_city`, `target_session_minutes` (NULL or 0 =
rotating, N = sticky for N minutes, 1..1440).

Distinct from the existing `country_code`/`city_name` membership filters:
those choose which proxies belong to the pool; these shape what the gateway
is asked for. The pool form shows them in their own "Residential targeting"
section, with help text saying so.

Effective target for a request = pool default, then each field the client
sent overrides the pool's field. If the pool is sticky and the client sent no
session, Rota derives one:
`hex(sha256(proxyUserID | poolID | floor(now / N minutes)))[:16]` with
`TTL = N minutes`. Stateless: same user + pool keeps the same exit for N
minutes, then rotates.

### 3. Provider capability: `Targeter`

```go
// Optional. Implemented by providers whose proxies accept targeting.
type Targeter interface {
    // Targetable reports whether a proxy this provider imported accepts
    // targeting (Byteful: the residential gateway host, not ISP/DC IPs).
    Targetable(address string) bool
    // TargetUsername returns the upstream username to send for t. stored is
    // the picked proxy's own username as imported (it may already carry
    // targeting from the source config, e.g. a residential country); the
    // provider replaces those parts. Error names an unsupported field.
    TargetUsername(stored string, t Target) (string, error)
}
```

Byteful mapping (from its docs, segments in this order):
`base` + `_c_<country>` + `_city_<city>` + `_s_<session>` + `_ttl_<n><m|h>`.
Example: `alice` + {us, charlotte, abc, 30m} → `alice_c_us_city_charlotte_s_abc_ttl_30m`.

`base` is the stored username with its targeting segments removed. Byteful
user ids contain underscores (`1_oGDQZ`) and list output can carry segments
the docs don't describe (`_m_general`), so strip only the known targeting
segments with their values (`_c_xx`, `_city_x`, `_s_x`, `_ttl_x`) and keep
everything else in place. When the request's target leaves a field empty,
the stored value stays (e.g. the source's residential country). The builder
must record one real `residential/list` line per protocol as a test fixture
before writing this function.
`Targetable`: host part equals `residential.byteful.com`.

`Info` gains `Capabilities []string` (`"targeting"`, `"balance"`), filled by
the registry from the interfaces a provider implements (not hand-written), so
the catalog cannot drift from the code.

### 4. Engine changes (`core/internal/proxy`)

- **Auth** (`user_auth.go`): parse the target before the cache lookup; cache
  and `InvalidateUser` stay keyed by the base username. Put the parsed
  `Target` in the request context.
- **Provider of a proxy**: the selector queries join `proxy_sources` to load
  the source's `provider` into a new `models.Proxy.Provider` field
  (`json:"-"`, not stored on `proxies`).
- **Selection** (`pool_chain.go`): when the effective target is non-zero, a
  pool only offers proxies where `providers.Get(p.Provider)` is a `Targeter`
  and `Targetable(p.Address)`. A pool with none is skipped like a pool with no
  live proxy (fallback continues). If the chain ends with nothing:
  `502` with body `no proxy in your pools supports targeting`.
  Pools with a default target apply the same filter even when the client
  sent nothing.
- **Upstream credentials**: on the picked proxy, use a copy whose `Username`
  is `TargetUsername(*p.Username, target)` (the proxy's stored upstream
  username, not the client's Rota username). The shared `*models.Proxy` in the
  selector is never mutated.
- **Connections**:
  - CONNECT/HTTPS: unchanged (one dial per tunnel) with the copied proxy.
  - Plain HTTP: targeted proxies get transports from a separate LRU cache
    keyed like today (`proto://addr|user:pass`), capacity 1000, evicted
    transports call `CloseIdleConnections`. Untargeted traffic keeps the
    existing cache.
- **Stats and health**: request stats stay per proxy row; health checks use
  the stored (untargeted) username.
- **Logs**: log the target fields, never the upstream username or password.

### 5. Provider capability: `Balancer`

```go
type Balance struct {
    CreditCents          *int64     `json:"credit_cents,omitempty"`
    ResidentialBytesLeft *int64     `json:"residential_bytes_left,omitempty"`
    MobileBytesLeft      *int64     `json:"mobile_bytes_left,omitempty"`
    NextExpiry           *time.Time `json:"next_expiry,omitempty"` // ISP/DC services
}
type Balancer interface {
    Balance(ctx context.Context, cfg json.RawMessage) (Balance, error)
}
```

Byteful: `GET /1.0/public/user/customer/retrieve` →
`credit_balance` (cents), `residential_bytes_left`, `mobile_bytes_left`
(only when the type is in `active_service_types`); `GET
/1.0/public/user/service/search?service_type=isp|datacenter&service_status=active`
→ earliest `service_expiry_datetime`, only if the source's `proxy_types`
include that type. Uses the existing `get` (429 backoff); the parsers need a
generic object variant since `get` returns `[]string` today.

Storage (migration): `proxy_sources.balance JSONB NULL`,
`balance_checked_at TIMESTAMPTZ NULL`, `balance_error TEXT NULL`.

Refresh: a service checks every enabled provider source whose provider is a
`Balancer` every 15 minutes (one at a time), plus
`POST /api/v1/sources/{id}/balance/refresh`. A failed refresh keeps the last
good `balance` and sets `balance_error`.

### 6. Low-balance alert

New table `source_alert_rules` (one per source, `UNIQUE(source_id)`,
`ON DELETE CASCADE`): `enabled`, `min_credit_cents`, `min_bytes_left`
(compared to `residential_bytes_left`), `webhook_url`, `webhook_method`,
`cooldown_minutes`, `last_fired_at`. Either threshold may be NULL; at least
one is required.

Checked right after each balance refresh. Fires when a set threshold is
crossed and the cooldown has passed. Sending reuses the pool alert sender:
refactor `AlertWatcher.fire`/`fireTelegram` into a shared function that takes
the JSON payload and the Telegram text. Payload:

```json
{"event":"source.low_balance","source_id":3,"source_name":"Byteful residential",
 "provider":"byteful","credit_cents":850,"residential_bytes_left":4100000000,
 "threshold":{"min_credit_cents":1000,"min_bytes_left":null},
 "fired_at":"2026-12-20T10:00:00Z"}
```

API: `GET/PUT/DELETE /api/v1/sources/{id}/alert-rule`, mirroring the pool
alert-rule handlers.

### 7. Integrations page

Route `/dashboard/integrations`, nav item between Sources and Pools.

```
Integrations
Proxy providers Rota can import from. Sponsors are listed first.

[logo] Byteful   Sponsor                         Connected: 2 sources
       Ethical residential, mobile, ISP and datacenter proxies ...
       Targeting · Balance                  [Connect]  [Get an account]
```

- Data: `GET /api/v1/providers` (now with `capabilities`) + `GET /api/v1/sources`
  to count connected sources per provider.
- "Connect" → `/dashboard/sources?add=<provider_id>`, which opens the add
  dialog with that type selected. "Get an account" → `Info.Website` with
  `utm_content=integrations`.
- Logo: the existing `/api/v1/providers/{id}/logo`, rendered with fixed
  dimensions (banner logos allowed here, unlike the dialog header).
- States: loading skeleton rows, error line with retry, and a footer line
  linking `docs/providers.md` ("Add your integration").

### 8. Sources page

- Provider source rows show a balance cell: e.g. `$8.50 · 4.1 GB left`, or
  `expires 12 Jan`, `—` when not a Balancer, a warning icon with the error as
  tooltip when the last refresh failed. Row menu: "Refresh balance",
  "Balance alert…" (dialog with the two thresholds, webhook URL, cooldown,
  same Telegram help as pool alerts).

### 9. Docs

- README: "Residential targeting" section with
  `curl -x http://scraper-01-country-us-session-abc123:pass@host:8000 https://api.ipify.org`,
  the grammar table, pool defaults, the error cases; balance and alert note;
  Integrations screenshot.
- `docs/providers.md`: `Targeter` and `Balancer` with the Byteful example.
- swagger: new fields and endpoints. Release notes: the username rule.

## Tests that pin the decisions

- Parser table: exact-match first; `scraper-01` untouched;
  `scraper-01-country-US-session-abc` → base `scraper-01`, {us, "", abc, 0};
  duplicate key, `ttl` without session, city without country, reserved `asn`,
  bad values → errors.
- Byteful `TargetUsername` exact strings, including a stored username that
  already has `_c_de` (replaced by `_c_us`, kept when the target has no
  country) and one with `_m_general` (kept); `Targetable` true only for the
  gateway host.
- Proxy-user create/rename rejects reserved segments; existing such user
  still authenticates.
- Chain: targeted request skips a pool of plain proxies and uses the fallback
  pool's gateway; with no capable proxy anywhere → 502 body above. Upstream
  sees the rewritten username (fake upstream asserts `Proxy-Authorization`).
- Sticky pool: same user+pool gets the same session within N minutes.
- LRU: 1001 distinct targeted usernames keep the cache at 1000.
- Balance: Byteful parsing from recorded JSON fixtures; refresh keeps the
  last good value on error.
- Alert: fires once below threshold, not again inside cooldown.

## Left to the builder

- Exact names of files/types beyond those above; migration version numbers.
- LRU implementation (`container/list` + map is enough; no dependency).
- Currency label for `credit_cents`: Byteful says "cents" without a currency;
  show `$` only after confirming USD in the Byteful dashboard, else show the
  number with "credit".
- How the add-source dialog reads `?add=` (existing `useUrlState` pattern).
- `dashboard/lib/types.ts`: `ProviderInfo.capabilities`, pool `target_*`,
  source `balance*`, the source alert rule type.
- The `400` on CONNECT is written before the tunnel is hijacked, like the
  existing 407.

## Calls made by Claude (for review)

- `400` for bad targeting syntax, `502` when no proxy supports targeting.
- Sticky session id derived from user + pool + time window (stateless) instead
  of stored sessions.
- Balance refresh every 15 minutes, one source at a time.
- `min_bytes_left` compares residential bytes only (mobile not alerted in v3).
- Capabilities are computed from interfaces, not declared in `Info`.
- Reserved keywords include `state` and `asn` now, so adding them later is not
  a breaking change.
