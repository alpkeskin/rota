# Rota v3.0.0 — Provider platform design

Date: 2026-12-12 · Status: draft, awaiting approval

## Intent

Make Rota the place proxy providers want to be integrated, so collaborations
like the Byteful sponsorship (v2.4.0) can be repeated and grown. v3.0.0 blends
three directions:

1. **Neutral multi-provider hub:** many providers, one panel.
2. **Deep sponsor integrations:** first-class features for partners (targeting,
   balance, a featured spot).
3. **Use-case positioning:** Rota told as the proxy layer for scraping and AI
   agents.

It also clears the backlog and open PRs. Everything ships as one **v3.0.0**
tag at the end. Work is built and merged phase by phase. Phase 1 is designed
in full here. Phases 2 and 3 are a roadmap and get their own design pass when
their turn comes.

## Goals

- A provider integration is **one Go file plus one logo**, with no dashboard
  code. Providers can open their own PR.
- Sponsors get visible value inside the product: featured placement, a signup
  link, and later targeting and balance.
- Self-hosting gets easier: plain Postgres works, and a lost admin password is
  recoverable.
- Every PR runs tests in CI.

## Non-goals

- Embedding the dashboard or DB into the core binary (user decision, 2026-09-20).
- A hosted or SaaS version of Rota.
- Billing, reselling, or buying proxies through Rota.

## Anti-goals (failure even if it works)

- **Phoning home by default.** Rota is self-hosted, and silent telemetry would
  cost community trust. Any partner metrics must be opt-in (decided in
  Phase 2).
- **A pay-to-play feel.** Sponsors are featured, but non-sponsor providers are
  still accepted and work just as well.
- Breaking existing Byteful sources on upgrade.

## Constraints

- Go layers: handler → service → repository → db. Schema changes go only
  through `core/internal/database/migrations.go`.
- `core/docs/swagger.json` is maintained by hand. **Never run `swag init`**
  (it drops the pool paths).
- `dashboard/lib/types.ts` stays in sync with the backend models.
- Dashboard UI uses the house components and the hairline design system
  (ADR-0003).
- Local macOS builds use `CGO_ENABLED=0 go build ./...`.
- v3 is a major release, so breaking API and data-model changes are allowed,
  but each one goes in the release notes with an upgrade path.

## Approaches considered (dashboard provider forms)

| | Approach | Trade-off |
|---|---|---|
| **A ✅** | Backend serves a small field schema per provider (`Info()` → fields, branding). The dashboard renders one generic form. | One file per provider. Costs a small home-grown schema format. |
| B | Standard JSON Schema + react-jsonschema-form | Standard format, but a heavy dependency that fights the design system. |
| C | Keep hand-written forms, one file per provider | Least work now, but every provider must write Go **and** React, which defeats the goal. |

**Picked: A.** It is the only option that keeps a contribution to one file.
The user accepted the recommendation.

## Delivery

- Integration branch **`release/v3`** off `main`. Each phase or work item is a
  PR into `release/v3`.
- Why not `main`: `docker-compose.yml` builds core and dashboard from source,
  so users on `main` would pick up a half-done v3 and its migrations.
- When all phases are done: one PR `release/v3` → `main`, release notes with
  breaking changes, then tag `v3.0.0`. The release workflow is tag-triggered.
- Order: Phase 1 → 2 → 3. Inside Phase 1, CI comes first so later PRs are
  tested.

---

## Phase 1: cleanup + provider platform (full design)

### 1.1 CI (from PR #73)

- Take `.github/workflows/ci.yaml`: core `go vet` and `go test ./...` against
  a Postgres 17 service (`ROTA_TEST_DSN`), plus dashboard lint. Also take the
  PR's `geoip_integration_test.go` fix.
- Add `CGO_ENABLED=0` if the runner needs it, and a dashboard `pnpm build`
  step (type errors fail the build).
- `AGENTS.md`: ask the author to cut it to commands plus a pointer to
  `CLAUDE.md` / `rota_brain/`, so there are not two sources of truth. If the
  author doesn't respond, merge `ci.yaml` ourselves and write a short
  `AGENTS.md` that points at `CLAUDE.md`, crediting the author.

### 1.2 Admin password recovery

- Today: `AdminRepository.Seed` only inserts when the table is empty, so a
  lost password has no reset path.
- New: if `ROTA_ADMIN_PASSWORD` is **explicitly set**, startup checks it
  against the stored hash for `ROTA_ADMIN_USER`. If it doesn't match, the hash
  is replaced and a warning is logged ("admin password reset from
  environment").
  - A generated password (env unset) never overwrites anything.
- Implementation: new repo method `ResetFromEnv(ctx, user, pass)`. Use
  bcrypt-compare before rehashing so restarts stay cheap. Call it from the
  same place as `Seed` in `server.go`.
- Consequence (document it in the README and the `.env.example` comment):
  while the env var is set, a password changed in the dashboard reverts on
  restart. Remove the var after recovery.
- Test: repository-level test with `ROTA_TEST_DSN`.

### 1.3 TimescaleDB optional (#53)

- Detect at migration start: `SELECT 1 FROM pg_available_extensions WHERE name='timescaledb'`.
  Store the result on `DB` as `HasTimescale`.
- Migrations:
  - The extension, hypertable, retention and compression statements (v1,
    `logs`, `proxy_requests`) run only when `HasTimescale` is true.
  - Plain tables get a `timestamp` index. Check whether one already exists.
  - Existing Timescale installs see no change.
- `dashboard_repository.go`: `time_bucket(...)` → `date_bin(interval, timestamp, TIMESTAMPTZ '2000-01-01')`.
  This works on PG ≥14 with or without Timescale, so there is one code path.
  Check that chart labels match the old ones (watch the `1d` buckets fixed in
  v2.3.0).
- `log_cleanup.go`:
  - With Timescale: unchanged.
  - Without: retention runs as a batched `DELETE ... WHERE timestamp < NOW() - INTERVAL` on
    the existing ticker, for both `logs` and `proxy_requests` (90 days, same as
    today).
  - Compression settings are ignored without Timescale. The health response
    gains a read-only `timescale: bool`, and the dashboard Settings page hides
    the compression field when it is false.
- Compose keeps the Timescale image by default. README documents plain
  Postgres ≥14. Badge text becomes "PostgreSQL 14+ / TimescaleDB".
- Tests: CI runs on plain Postgres 17, so the non-Timescale path is covered.
  Optionally add a second matrix entry with the Timescale image.

### 1.4 Provider platform

**Go (`core/internal/providers`)**

```go
type FieldType string // "text" | "secret" | "select" | "multiselect" | "country" | "number" | "bool"

type Option struct{ Value, Label string }

type Field struct {
    Key      string    `json:"key"`
    Label    string    `json:"label"`
    Type     FieldType `json:"type"`
    Required bool      `json:"required"`
    Options  []Option  `json:"options,omitempty"`
    Default  any       `json:"default,omitempty"`
    Help     string    `json:"help,omitempty"`
}

type Info struct {
    ID          string  `json:"id"`
    Name        string  `json:"name"`
    Description string  `json:"description"`
    Website     string  `json:"website"`          // signup link, UTM allowed
    Promo       string  `json:"promo,omitempty"`  // e.g. "Code ROTA10: 10% off residential"
    Sponsor     bool    `json:"sponsor"`
    Fields      []Field `json:"fields"`
}

type Provider interface {
    Info() Info
    Validate(cfg json.RawMessage) error
    Fetch(ctx context.Context, cfg json.RawMessage) ([]string, error)
}
```

- `SecretFields()` is removed. Secrets are the fields with `Type == "secret"`.
  `Redact` and `MergeSecrets` derive them from `Info().Fields`.
- `Register(p)` takes the ID from `Info().ID`.
- Logo: `logos/<id>.svg`, embedded with `//go:embed logos/*.svg`, so it ships
  in the same PR as the provider file. Byteful's logo moves from
  `static/sponsors/byteful.svg`; README keeps its own copy.
- `Exclusive` stays as is.
- `Validate` stays authoritative. The field schema only drives the UI.
- Byteful is ported to `Info()`. Its config keys stay the same
  (`public_key`, `private_key`, `proxy_types`, `protocol`, `country`), so
  existing sources keep working with no data migration.

**API**

- `GET /api/v1/providers` returns `[]Info`, sponsors first, then by name. JWT
  protected like the other routes. Handler → `providers` package (no DB, so no
  service or repo layer is needed).
- `GET /api/v1/providers/{id}/logo` returns `image/svg+xml` from the embed,
  with long cache headers. It is public, so `<img>` works without a token.
- Add both to `core/docs/swagger.json` by hand.

**Dashboard**

- `lib/types.ts`: `ProviderInfo`, `ProviderField`. `BytefulConfig` is removed,
  and `provider_config` becomes `Record<string, unknown>`.
- `lib/api.ts`: `getProviders()`.
- New `components/ProviderFields.tsx` maps each field type to a house
  component:
  - text / number → `Input`
  - secret → `Input type=password`; on edit it shows "leave empty to keep"
    (matches `MergeSecrets`)
  - select → `Select`
  - multiselect → checkbox group
  - country → `Input` (2 letters, lowercased; `GeoSelector` builds pools, so it does not fit)
  - bool → `Switch`
- `sources/page.tsx`:
  - The Type select lists "URL list" + `getProviders()`.
  - Byteful-specific state and code are replaced by `ProviderFields`.
  - A provider header shows logo, description, promo, signup link and a
    "Sponsor" badge.
  - Required-field checks are generic. The server stays the final validator.
  - The list column shows `Info.Name` + a generic summary (the first select or
    multiselect value).

**Contributor path**

- `docs/providers.md`: how to add a provider. Covers the interface, field
  types, secrets, the logo, testing with `httptest` (pattern from
  `byteful_test.go`), and the PR checklist.
- Contract test `providers/contract_test.go` loops over the registry and
  checks for each provider:
  - non-empty ID, name and website
  - unique field keys
  - valid field types; select/multiselect have options
  - the logo exists in the embed
  - `Validate("{}")` returns an error
  - `Redact` masks every secret field

  A new provider gets this coverage for free.
- `.github/PULL_REQUEST_TEMPLATE/provider.md` (optional, small).
- README: an "Integrations" section listing the providers, plus "Are you a
  provider? Add yours → docs/providers.md".

### 1.5 PR #69 (TLS CONNECT for https upstreams + protocol filter)

- Changes requested on 2026-12-01, no update since 2026-12-02.
- Give the author until **2026-12-19** (one week). After that, Rota implements
  TLS-wrapped CONNECT and the protocol filter on `release/v3` itself,
  crediting the author (`Co-authored-by`).
- In both cases the migration number follows `release/v3`'s latest, and the
  three blocking bugs from the review must be gone with tests:
  - `rows.Close()` placement
  - literal `\n` in SQL
  - stray fork migrations

### Phase 1 done when

- CI is green on `release/v3`: `go vet`, `go test ./...` (plain PG17),
  dashboard lint and build.
- Rota boots and works end-to-end on plain Postgres 17 and on TimescaleDB:
  proxy request, dashboard charts, log retention.
- An existing v2.4.0 DB with a Byteful source upgrades cleanly, and the source
  still fetches.
- Setting `ROTA_ADMIN_PASSWORD` and restarting lets you log in with it.
- The Byteful source form is rendered entirely from `/api/v1/providers`, and
  `grep -ri byteful dashboard/` finds nothing outside assets.
- `docs/providers.md` exists and the contract test passes.

---

## Phase 2: deep sponsor integrations (roadmap, designed later)

- **Targeting (country/session) for residential gateways.**
  - Likely shape: an optional `Targeter` capability where the provider rewrites
    gateway credentials per request, from a Rota user/pool setting or from
    proxy-auth username parameters (`user-country-us-session-abc`).
  - Alternative: add `username` to the `UNIQUE(address, protocol)` constraint
    (breaking, allowed in v3).
- **Balance and quota:** an optional `Balancer` capability
  (`Balance(ctx, cfg) (Balance, error)`), shown on the source row and the
  dashboard. Can feed an alert at low balance using the existing alert watcher.
- **Integrations catalog page** in the dashboard: every provider, sponsors
  featured, "Connect" opens a prefilled source form.
- **Partner metrics:** opt-in only (see anti-goals). Open question for
  Phase 2: off by default with anonymous counts, or attribution through signup
  links only.

## Phase 3: use-case positioning (roadmap, designed later)

- README / landing rewrite around scraping and AI agents. New screenshots and
  a provider grid.
- Copy-paste examples: Python requests/httpx, Playwright, Scrapy, Node, and
  agent frameworks.
- Small features those flows need, decided then (e.g. sticky sessions via
  proxy username parameters if Phase 2 doesn't already cover them).

## Release (end of Phase 3)

- Release notes with breaking changes:
  - `Provider` interface change (affects forks)
  - `BytefulConfig` type removal
  - the admin-password env behaviour
  - Phase 2 data-model changes
- Upgrade guide.
- Tag `v3.0.0` on `main` after merging `release/v3`.

## Calls made by Claude (for review)

- `release/v3` integration branch instead of merging phases to `main`.
- Explicit `ROTA_ADMIN_PASSWORD` overwrites the stored password on every boot
  where it differs.
- `date_bin` replaces `time_bucket` everywhere (one code path).
- Without Timescale, retention uses DELETE and compression is hidden.
- `SecretFields()` is replaced by `secret`-typed fields.
- Logos are embedded in the core.
- The providers list needs auth; logo URLs don't.
- PR #69 author deadline: 2026-12-19.
- `AGENTS.md` cut down to a pointer.
- No default telemetry (anti-goal).

## Left to the builder

- Exact component markup and copy in the dashboard, within ADR-0003.
- Batch size and schedule for DELETE-based retention.
- Whether CI adds a Timescale matrix entry.
- Wording of `docs/providers.md` and the README Integrations section.
