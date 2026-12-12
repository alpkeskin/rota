# Rota v3.0.0 Phase 2: provider capabilities (targeting, balance, catalog)

Parent spec: `docs/superpowers/specs/2026-12-12-v3-platform-design.md`
(Phase 2 section). Branch: `release/v3`. Ships inside `v3.0.0`, no separate
release.

## Intent

Phase 1 made providers self-describing. Phase 2 lets a connected provider be
*used to the full* inside Rota, so a provider gets a concrete answer to "what
do my customers get by connecting me to Rota?":

- clients pick the residential exit (country, city, sticky session) through
  Rota, in one provider-neutral syntax;
- the admin sees the provider balance next to the source and is warned before
  it runs out;
- a dashboard page shows every integration, sponsors first, one click to
  connect.

**Plug and play is the main constraint.** Byteful is the only coded provider
today, and the next one will support a different subset, put targeting in a
different place (username, password, host or port) and report balance in
different units. So every capability is described by the provider as data
(which fields, which limits, which meters) plus one function that applies
it. The engine, API and dashboard only read those descriptions; none of them
branches on a provider id. A gateway from a provider with no Go integration
can still be targeted through a built-in, template-based "Custom gateway"
source.

## Decisions (made by the user, 2026-12-12)

| Topic | Decision |
|---|---|
| Who picks the target | Pool default **and** client per request; the client overrides the pool field by field. |
| Client syntax | Rota's own, provider-neutral: `<user>-country-us-city-london-session-abc-ttl-30m`. Rota maps it per provider. |
| Target keys | **Rota's vocabulary only.** Rota defines the keys; a provider declares which of them it supports. No provider-specific keys. |
| Keys in v3 | country, city, session, ttl. Later keys (state, asn, ...) are added to the vocabulary once and work for every provider that declares them. |
| Target the picked proxy can't serve | Select only proxies whose provider supports every requested key; if none, fail with a clear error. Never silently ignore. |
| HTTP keep-alive for targeted requests | Bounded cache (about 1000 transports, least recently used evicted). |
| Balance display | Source row + low-balance alert. |
| Low-balance alert destination | Per-source alert rules (threshold + webhook + cooldown), same sender as pool alerts. |
| Pool default target form | Country + city + session mode (rotating, or sticky for N minutes). |
| Providers with no Go integration | A built-in **Custom gateway** source: the admin enters the gateway and templates; no code. |
| One gateway, two sources (same provider's second account, or a Custom gateway on a host another source imports) | Refused with a clear error, across all providers (user decision, 2026-12-13). Proxies stay unique per `address + protocol`. |
| Integrations catalog | A separate dashboard page. |
| Partner metrics | UTM-tagged links only. Rota sends no data anywhere. |

## Goals

1. Targeted residential traffic through Rota, with the same client syntax for
   every provider.
2. Provider balance visible and alerted on, without leaving Rota.
3. An Integrations page that works as the providers' showcase.
4. A coded provider with these capabilities stays "one Go file (+ an SVG for
   sponsors)"; a gateway-only provider needs no code at all.
5. Everything provider-specific lives in `core/internal/providers/`.

## Non-goals

- Keys beyond country, city, session, ttl in v3.
- Targeting on the global (no-credentials) rotation path: it has no username
  to carry parameters.
- Buying or topping up from Rota.
- Any telemetry, phone-home, or partner reporting.
- Runtime plugins (external processes, WASM, webhooks). Coded providers are
  compiled in; the Custom gateway covers the no-code case.
- Balance for Custom gateway sources (there is no API to ask).

## Anti-goals (failure even if it works)

- A client asks for `country-us` and silently gets another country.
- A provider receives a key it did not declare.
- `if provider == "byteful"` (or any provider id) anywhere outside
  `core/internal/providers/`.
- Memory grows with the number of distinct session ids.
- An existing proxy user can no longer log in after the upgrade.
- Rota contacts any server other than the provider APIs the admin configured.
- Provider credentials or rewritten upstream credentials appear in API
  responses or logs.

## Constraints

- Layers: handler → service → repository → db. Schema only via
  `core/internal/database/migrations.go`. Keep `dashboard/lib/types.ts` in sync.
- `core/docs/swagger.json` is edited by hand (never `swag init`).
- Dashboard follows ADR-0003 and the antislop rules (no em dash in UI copy,
  WCAG AA, states for empty/loading/error, no invented assets).
- Must work on plain PostgreSQL 14+ and with TimescaleDB.
- Byteful API: 20 requests/second per customer, shared across keys; 429 →
  exponential backoff (already in `byteful.get`).

## Approaches considered

**Targeting mechanism**

1. **Rewrite the upstream per request (chosen).** The provider maps a neutral
   `Target` onto the picked proxy's address, username and password. Sessions
   are unbounded strings, so nothing is stored per target.
2. **One proxy row per target** (add `username` to `UNIQUE(address, protocol)`).
   Rejected: countries × cities is large, sessions are unbounded, and every row
   would need health checks.
3. **Pass provider-native syntax through.** Rejected by the user: ties client
   code to one provider.

**How providers plug in**

1. **Declarative capability + one apply function, compiled in (chosen).**
   The provider returns what it supports as data; the engine and dashboard are
   generic over it.
2. **Plus a template provider (chosen, together with 1).** Covers the many
   providers whose gateways take parameters in the username or password,
   without code.
3. **Runtime plugins** (go-plugin processes, WASM, webhooks). Rejected:
   operational and security cost a self-hosted OSS tool doesn't need.
4. **Fully data-driven providers** (YAML describing APIs). Rejected for API
   features (auth, paging, backoff and balance responses differ too much);
   kept only for the gateway case, which is approach 2.

## Design

### 1. Target vocabulary and client syntax (`core/internal/providers/target.go`)

```go
// Target is a request for a specific exit. Empty fields mean "no preference".
type Target struct {
    Country string        // ISO 3166-1 alpha-2, lower case
    City    string        // [a-z0-9_]+, lower case
    Session string        // [A-Za-z0-9]{1,64}
    TTL     time.Duration // 0 = provider default; only with Session
}

// Rota's key vocabulary. Adding a key = a Target field, an entry here,
// parsing, and providers opting in. Clients never see provider syntax.
const (
    KeyCountry = "country"
    KeyCity    = "city"
    KeySession = "session"
    KeyTTL     = "ttl"
)
var TargetKeys = []string{KeyCountry, KeyCity, KeySession, KeyTTL}

func (t Target) IsZero() bool
func (t Target) Keys() []string // the keys t sets
```

Client username grammar (the part before `:` in `user:pass@rota:8000`):

```
<base>(-<key>-<value>)*      key ∈ TargetKeys
```

- Parsing: first try the whole string as a proxy-user name (exact match keeps
  every existing user working, also after new keys are added). Otherwise split
  at the first `-<key>-` where key is in `TargetKeys`; the left side is the
  base username.
- Values: country `[a-z]{2}` (case-insensitive input); city `[a-z0-9_]+`;
  session `[A-Za-z0-9]{1,64}`; ttl `<n>m|<n>h`, at least 1m. A key may appear
  once. `ttl` without `session` and `city` without `country` are errors.
- New rule for proxy-user names (create and rename only): a name may not
  contain `-<key>-` for any key in `TargetKeys`. Existing names are not
  touched; such a user keeps working by exact match but cannot use targeting.
  Return 400 with the reason.
- Bad syntax or values: `400 Bad Request` with a plain-text body naming the
  parameter (not 407, so clients don't retry with credentials). On CONNECT it
  is written before the tunnel is hijacked, like the existing 407.

### 2. Provider capability: targeting (`core/internal/providers/provider.go`)

```go
// Upstream is what the engine dials: one proxy's address and credentials.
type Upstream struct {
    Address  string // host:port
    Username string
    Password string
}

// Targeting is what one source's proxies accept. Built once per source.
type Targeting struct {
    Keys       []string      // subset of TargetKeys
    MaxTTL     time.Duration // 0 = no ttl support (even if KeySession is set)
    Targetable func(u Upstream) bool                     // nil = every proxy of the source
    Apply      func(u Upstream, t Target) (Upstream, error)
}

// Targeter is optional. cfg is the source's provider_config. Return
// (nil, nil) when this source's proxies can't be targeted.
type Targeter interface {
    Targeting(cfg json.RawMessage) (*Targeting, error)
}
```

- `Apply` may change any of address, username and password, so username-,
  password-, host- and port-based schemes all fit. It receives the proxy's
  stored upstream (as imported, which may already carry targeting from the
  source config) and must replace, not append, parts the target sets; fields
  the target leaves empty keep the stored value.
- Session ids come from Rota as `[A-Za-z0-9]{1,64}`; a provider with a
  narrower format maps them deterministically inside `Apply` (same input →
  same output).
- `Info` gains `Capabilities []string` (`"targeting"`, `"balance"`), filled
  by the registry from the interfaces a provider implements, never by hand.
- Contract test additions, for every registered Targeter: `Keys ⊆ TargetKeys`;
  `Apply` with a zero `Target` returns the upstream unchanged; `Apply` is
  deterministic.

**Byteful** (`byteful.go`): `Keys = [country, city, session, ttl]`,
`MaxTTL = 24h`, `Targetable` = host is `residential.byteful.com` or
`mobile.byteful.com`.

Mobile proxies (user decision, 2026-12-13): `proxy_types` gains `mobile`.
`Fetch` asks `GET /1.0/public/user/mobile/list` exactly like residential
(`list_count=1`, `list_session_type=rotating`, `list_format`, optional
`country_id`), giving one gateway line on `mobile.byteful.com:15678`. The
docs list the same username segments for mobile, so `Apply` is shared. The
`mobile_bytes` meter applies when `mobile` is selected. `Apply`
rewrites only the username: base + `_c_<country>` + `_city_<city>` +
`_s_<session>` + `_ttl_<n><m|h>` (TTL rounded up to whole minutes, shown as
`h` when it divides evenly). Example: `alice` + {us, charlotte, abc, 30m} →
`alice_c_us_city_charlotte_s_abc_ttl_30m`.

Base username: the docs give no charset for proxy-user ids (10 to 32 chars,
example list output starts `1_oGDQZ`), so underscores inside the id must
survive. Parse the stored username **from the right**: repeatedly strip a
trailing `_<key>_<value>` (or a bare `_smartpath`) while key is one the
gateway documents (`c`, `state`, `city`, `zip`, `asn`, `s`, `ttl`, `m`) and
the value matches that key's shape (`c`: two letters; `ttl`: `\d+[mhd]`;
others: `[A-Za-z0-9]+`, `city`/`state` also `_`); what remains is the id.
Rewritten keys (`c`, `city`, `s`, `ttl`) are replaced, every other segment
(`_m_general`, a source-level `_state_x`) is kept in its original order, and
targeted segments are inserted right after the id in the order
`c, city, s, ttl` as in the docs' combined example. A target with a city but
no country keeps the source's stored `_c_x` (city requires country on both
sides). The builder records one real `residential/list` line per protocol
(rotating, with and without `country_id`) as test fixtures before writing
this function; the docs show no rotating or `list_format=http` example.

City values: Byteful's `city_alias` format is undocumented (its only example
is "City of Lights"); the docs use `_city_london` and require state aliases as
lowercase with spaces as underscores. Rota's `[a-z0-9_]+` city value is sent
as is. Before release, check one multi-word city (e.g. `new_york`,
`los_angeles`) against a real account and record the result in
`docs/providers.md`.

### 3. Custom gateway provider (`core/internal/providers/gateway.go`)

A built-in provider, id `gateway`, name "Custom gateway", not a sponsor. One
source = one gateway; `Fetch` returns that single line, so the gateway is
imported, health-checked and pooled like any proxy.

Config fields (Phase 1 field schema):

| key | type | notes |
|---|---|---|
| `address` | text, required | `host:port` |
| `protocol` | select, required | the upstream protocols Rota dials today (http, socks4, socks5); https only once #69 lands |
| `username` | text | |
| `password` | secret | |
| `username_template` | text | e.g. `{username}[-country-{country}][-city-{city}][-session-{session}][-sesstime-{ttl_minutes}]` |
| `password_template` | text | e.g. `{password}[_country-{country}][_session-{session}][_lifetime-{ttl_minutes}m]` |
| `address_template` | text | e.g. `[{country}.]gate.example.com:7000` |
| `max_ttl_minutes` | number | default 1440; 0 = provider takes no ttl |

Template rules (one small renderer, used for all three strings):

- Placeholders: `{username}`, `{password}`, `{country}`, `{COUNTRY}`
  (upper case), `{city}`, `{session}`, `{ttl_minutes}`, `{ttl_seconds}`.
- `[...]` is an optional segment: emitted only when every placeholder inside
  it has a value. No nesting. Literal `[`, `]`, `{`, `}` are escaped by
  doubling.
- `Keys` = the target keys whose placeholders appear anywhere in the three
  templates (`{COUNTRY}` counts as country, both ttl forms as ttl). An empty
  template means "leave this part as stored".
- `Validate` rejects unknown placeholders, unbalanced brackets, a target
  placeholder outside a `[...]` segment (it would render empty for requests
  without that key), and an `address_template` that doesn't render to
  `host:port`.
- `Targeting` returns nil when no template uses a target key (plain gateway).

Logo: none (no invented assets). The contract test requires a logo only for
sponsors; the dashboard shows the name alone when a provider has no logo.
`Website` points at the README's "Residential targeting" section.

### 3b. Gateway ownership (replaces Phase 1's `Exclusive`)

Proxies are unique per `(address, protocol)`, so two sources that import the
same gateway would overwrite each other's credentials and `source_id` (and
with it the targeting rules) on every fetch. Phase 1 guarded only Byteful
residential, only against other Byteful sources.

```go
// Exclusive is implemented by providers whose sources import fixed
// endpoints. Each key is "host:port|protocol", lower case.
type Exclusive interface {
    ExclusiveKeys(cfg json.RawMessage) []string
}
```

- Byteful: `residential.byteful.com:8765|<protocol>` when `residential` is
  selected, `mobile.byteful.com:15678|<protocol>` when `mobile` is.
- Custom gateway: `<address>|<protocol>` from its config.
- The source handler compares the new config's keys with the keys of **every**
  other provider source, whatever its provider, and refuses an overlap with
  `gateway <host:port> (<protocol>) is already imported by source "<name>"`.
- Plain URL lists are not checked (their lines are unknown until fetched).

### 4. Engine changes (`core/internal/proxy`)

- **Auth** (`user_auth.go`): parse the target before the cache lookup; cache
  and `InvalidateUser` stay keyed by the base username. Put the parsed
  `Target` in the request context.
- **Targeting per proxy**: the selector queries join `proxy_sources` to get
  each proxy's source `provider` and `provider_config`. On refresh the
  selector builds one `*providers.Targeting` per source (via `Targeter`, with
  errors logged and the source treated as not targetable) and keeps, per
  proxy, a pointer to it, or nil. Not stored on `proxies`, not in JSON.
- **Effective target** = pool default, then each field the client sent
  overrides the pool's field (see §5 for sticky pools).
- **Eligibility** for a non-zero effective target: the proxy's targeting is
  non-nil, `Targetable(upstream)` is true (or nil), every key of the target is
  in `Keys`, and a TTL, if set, is ≤ `MaxTTL`. A pool with no eligible live
  proxy is skipped like a pool with no live proxy (fallback continues). If the
  chain ends with nothing: `502` with a plain-text body naming the keys no
  candidate supported, e.g. `no proxy in your pools supports: city`, or
  `no live proxy in your pools supports this target` when every key is
  supported somewhere but nothing eligible is live.
- **Upstream**: on the picked proxy, call `Apply` and dial a copy of the proxy
  with the returned address, username and password. The selector's shared
  `*models.Proxy` is never mutated. An `Apply` error marks that proxy
  ineligible for this request and selection continues.
- **Connections**:
  - CONNECT/HTTPS: unchanged (one dial per tunnel) with the copy.
  - Plain HTTP: targeted copies get transports from a separate LRU cache keyed
    like today (`proto://addr|user:pass`), capacity 1000; evicted transports
    call `CloseIdleConnections`. Untargeted traffic keeps the existing cache.
- **Stats and health**: request stats stay per proxy row; health checks use
  the stored, untargeted upstream.
- **Logs**: log the target fields, never the rewritten upstream.

### 5. Pool default target

New column on `proxy_pools` (migration): `default_target JSONB NULL`, shape
`{"country":"us","city":"london","sticky_minutes":30}`, every key optional.
Vocabulary keys use the same names as `TargetKeys`, so a later key needs no
migration. `sticky_minutes`: absent/0 = rotating, 1..1440 = sticky.

Distinct from the existing `country_code`/`city_name` membership filters:
those choose which proxies belong to the pool; this shapes what the gateway
is asked for. The pool form shows it in its own "Residential targeting"
section with help text saying so, and that requests through the pool only
use proxies that support these fields.

Sticky pool and the client sent no session: Rota derives one,
`hex(sha256(proxyUserID | poolID | floor(now / N minutes)))[:16]`, with
`TTL = N minutes`. Stateless: same user + pool keeps the same exit for N
minutes, then rotates.

### 6. Provider capability: balance

```go
// Meter is one balance figure a provider reports.
type Meter struct {
    Key      string     `json:"key"`   // stable within the provider, e.g. "credit"
    Label    string     `json:"label"` // e.g. "Credit", "Residential traffic"
    Kind     string     `json:"kind"`  // "money" | "bytes" | "count" | "date"
    Value    *int64     `json:"value,omitempty"`    // money in minor units; bytes; count
    Limit    *int64     `json:"limit,omitempty"`    // same unit, when the plan has a cap
    Currency string     `json:"currency,omitempty"` // ISO 4217 for money; "" = unknown
    Date     *time.Time `json:"date,omitempty"`     // for "date", e.g. plan expiry
}

type Balancer interface {
    Balance(ctx context.Context, cfg json.RawMessage) ([]Meter, error)
}
```

The dashboard renders by kind (money with its currency or as a plain number
when unknown, bytes as GB/TB, dates as "expires 12 Jan"), never by key.

**Byteful** meters: `credit` (money, `credit_balance` cents; currency "": the
schema says only "in cents", while store credit is sold in dollars and credit
facilities report `usd`, so set `USD` only once a real account confirms it); `residential_bytes` and
`mobile_bytes` (bytes, only for types in `active_service_types`; `Limit` from
`/user/residential/summary` when available); `isp_expiry` and
`datacenter_expiry` (date, earliest active `service_expiry_datetime`, only
when the source's `proxy_types` include that type). The docs' example is
`'2023-10-12 10:00:00'` with no zone: parse both that form and RFC 3339, and
treat a zone-less value as UTC. Uses the existing `get`
(429 backoff); it needs an object-returning variant since `get` returns
`[]string` today.

Storage (migration): `proxy_sources.balance JSONB NULL` (the meter list),
`balance_checked_at TIMESTAMPTZ NULL`, `balance_error TEXT NULL`.

Refresh: a service checks every enabled source whose provider is a
`Balancer` every 15 minutes, one at a time, plus
`POST /api/v1/sources/{id}/balance/refresh`. A failed refresh keeps the last
good `balance` and sets `balance_error`.

### 7. Low-balance alerts

New table `source_alert_rules`: `id`, `source_id` (`ON DELETE CASCADE`),
`meter_key`, `below BIGINT NOT NULL`, `enabled`, `webhook_url`,
`webhook_method`, `cooldown_minutes`, `last_fired_at`,
`UNIQUE(source_id, meter_key)`.

- Money/bytes/count meters fire when `value < below` (same unit as the
  meter). Date meters fire when fewer than `below` days remain.
- Checked right after each balance refresh; fires when the condition holds
  and the cooldown has passed. A rule whose meter is missing from the latest
  balance does nothing.
- Sending reuses the pool alert sender: refactor `AlertWatcher.fire` /
  `fireTelegram` into a shared function that takes the JSON payload and the
  Telegram text. Payload:

```json
{"event":"source.low_balance","source_id":3,"source_name":"Residential",
 "provider":"byteful","meter":{"key":"credit","label":"Credit","kind":"money",
 "value":850,"currency":""},"below":1000,"fired_at":"2026-12-20T10:00:00Z"}
```

API: `GET /api/v1/sources/{id}/alert-rules`, `PUT` and `DELETE
/api/v1/sources/{id}/alert-rules/{meter_key}`, shaped like the pool
alert-rule handlers.

### 8. Integrations page

Route `/dashboard/integrations`, nav item between Sources and Pools.

```
Integrations
Proxy providers Rota can import from. Sponsors are listed first.

[logo] Byteful   Sponsor                         Connected: 2 sources
       Ethical residential, mobile, ISP and datacenter proxies ...
       Targeting · Balance                  [Connect]  [Create an account]

       Custom gateway                            Connected: 0 sources
       Any provider's residential gateway, targeted with templates.
       Targeting                            [Connect]  [Setup guide]
```

- Data: `GET /api/v1/providers` (now with `capabilities`) + `GET
  /api/v1/sources` to count connected sources per provider.
- "Connect" → `/dashboard/sources?add=<provider_id>`, which opens the add
  dialog with that type selected. The link button → `Info.Website`; for
  sponsors it carries `utm_content=integrations`.
- Logo: the existing `/api/v1/providers/{id}/logo` with fixed dimensions;
  no logo → name only.
- States: loading skeleton rows, error line with retry, and a footer line
  linking `docs/providers.md` ("Add your integration").

### 9. Sources page

- Provider source rows show a balance cell built from the meters by kind,
  e.g. `8.50 credit · 4.1 GB left` or `expires 12 Jan`; `—` when the provider
  has no balance; a warning icon with the error as tooltip when the last
  refresh failed. Row menu: "Refresh balance" and "Balance alerts…" (one row
  per meter: threshold, webhook URL, cooldown; same Telegram help as pool
  alerts). Both only for Balancer providers (from `capabilities`).
- The Custom gateway form shows a live preview under the templates: the
  rendered username/password/address for a sample target (`country=us,
  session=abc123, ttl=30m`), password masked.

### 10. Docs

- README: "Residential targeting" section: `curl -x
  http://scraper-01-country-us-session-abc123:pass@host:8000
  https://api.ipify.org`, the key table, pool defaults, error cases, and the
  Custom gateway with two template examples. Balance and alert note.
  Integrations screenshot.
- `docs/providers.md`: `Targeter` (`Targeting`, `Apply` rules) and `Balancer`
  (meters), with Byteful as the example; when to write Go vs use Custom
  gateway.
- swagger: new fields and endpoints. Release notes: the username rule.

## Tests that pin the decisions

- Parser table: exact-match first; `scraper-01` untouched;
  `scraper-01-country-US-session-abc` → base `scraper-01`, {us, "", abc, 0};
  duplicate key, `ttl` without session, city without country, unknown value
  formats → errors.
- Eligibility with two fake providers in one pool: A supports
  {country, session}, B supports {country, city}. `country-us` may use both;
  `city-paris` only B; `session-x-ttl-48h` with A's `MaxTTL=24h` → none →
  502 naming the reason. A fake provider that rewrites the password and one
  that rewrites the address: the fake upstream sees the rewritten values.
- Contract: every Targeter's keys ⊆ `TargetKeys`; zero target is a no-op.
- Byteful `Apply` exact strings, including a stored username with `_c_de`
  (replaced by `_c_us`, kept when the target has no country) and one with
  `_m_general` (kept); `Targetable` true only for the gateway host.
- Gateway templates: optional segments dropped when empty; `{COUNTRY}` upper
  case; `Keys` derived from placeholders; Validate rejects unknown
  placeholders, unbalanced brackets, a bare target placeholder, a bad
  address template.
- Proxy-user create/rename rejects `-<key>-` names; an existing such user
  still authenticates.
- Sticky pool: same user+pool gets the same session within N minutes.
- LRU: 1001 distinct targeted upstreams keep the cache at 1000.
- Balance: Byteful meters from recorded JSON fixtures; refresh keeps the last
  good value on error.
- Alerts: money and date rules fire once below threshold, not again inside
  cooldown; a rule for a missing meter does nothing.
- A grep-style test or review check: no provider id string outside
  `core/internal/providers/` and test fixtures.

## Left to the builder

- Exact names of files/types beyond those above; migration version numbers.
- LRU implementation (`container/list` + map is enough; no dependency).
- How the add-source dialog reads `?add=` (existing `useUrlState` pattern).
- `dashboard/lib/types.ts`: `ProviderInfo.capabilities`, pool
  `default_target`, source `balance*`, `Meter`, source alert rule type.

## Calls made by Claude (for review)

- `400` for bad targeting syntax, `502` when no proxy supports the target.
- Targeting is built per source (not per provider), because a Custom gateway's
  rules live in its config.
- Sticky session id derived from user + pool + time window (stateless).
- Balance refresh every 15 minutes, one source at a time.
- Balance is a generic meter list; alerts target a meter key.
- Custom gateway: `[...]` optional segments, three templates
  (username/password/address); no balance; no logo, so the logo requirement
  applies to sponsors only.
- Capabilities are computed from interfaces, not declared in `Info`.
