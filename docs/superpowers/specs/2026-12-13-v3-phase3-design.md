# Rota v3.0.0 Phase 3: scraping and AI agent positioning

Status: draft, 2026-12-13. Parent: `2026-12-12-v3-platform-design.md` (Phase 3
roadmap). Builds on Phase 2 (`2026-12-12-v3-phase2-design.md`): the client
target syntax `<user>-country-us-session-abc-ttl-30m` is the base of
everything here.

## Intent

Rota should read, at first glance, as the tool you put between your scraper or
AI agent and your proxy providers. Today the README opens as a generic "proxy
rotation platform", there are no runnable examples, and agents have no direct
way to use Rota. The audience this brings (scraping and agent builders) is
what makes Rota worth integrating for proxy providers, which is the v3 goal.

Phase 3 has two parts, chosen by the user:

1. **README and examples** around scraping and agents.
2. **An MCP server in the core**, so an AI agent can fetch a page through Rota
   or get a targeted proxy address, with a proxy user's identity.

No separate landing site (user decision).

## Goals

- A visitor understands in one screen what Rota does for a scraper or agent,
  and can make a first targeted request within the Quick Start.
- Copy-paste examples that run against a local Rota without edits beyond the
  credentials.
- An agent (Claude Desktop, Claude Code, Cursor, any MCP client) can, with one
  URL and a proxy user's credentials:
  - fetch a URL from a chosen country or sticky session and get readable text;
  - get a proxy URL with a target, for its own browser or HTTP client.

## Non-goals

- Admin tools over MCP (pool health, balance, sources): user chose fetch +
  proxy only.
- A separate landing site, a hosted service, or a published npm/PyPI package.
- Rendering JavaScript in `fetch_url` (no headless browser in the core). The
  Playwright and browser-use examples cover JS-heavy sites via `get_proxy`.
- New proxy-engine behavior beyond §4b: MCP requests use the proxy port
  unchanged. The one engine change is enforcing `requests_per_minute`, which
  the README already promises (user decision, see §4b).

## Anti-goals (a failure even if it works)

- An MCP request that follows different rules than the proxy port: other
  pools, no rate limit, no usage record, a target honoured differently.
- MCP open to every proxy user after an upgrade without the admin choosing it.
- Failed MCP logins locking the admin login for everyone (the login
  endpoint's global lockout).
- Credentials or fetched content in logs.
- Rota becoming an open fetcher for internal addresses that bypasses the
  upstream proxy.
- Examples that silently go stale: an example that no longer runs is worse
  than none.

## Approaches (user picked A)

- **A. Official MCP Go SDK; `fetch_url` sends through Rota's own proxy port.**
  The SDK handles the protocol (initialize, tool listing, sessions, streaming).
  The fetch goes to `127.0.0.1:<PROXY_PORT>` as `<user>[-target]:<password>`,
  so auth, pool chain, targeting, retries, `requests_per_minute` and usage
  logging are exactly the proxy port's. Cost: one local hop and two new
  dependencies (`github.com/modelcontextprotocol/go-sdk` v1.9.x,
  `github.com/JohannesKaufmann/html-to-markdown/v2` v2.5.x).
- B. SDK, but `fetch_url` calls the pool chain in-process: no hop, but auth,
  rate limit, target parsing and usage recording wired a second time and free
  to drift from the proxy port.
- C. Hand-written JSON-RPC: no MCP dependency, but protocol versions and
  streaming edge cases become Rota's to maintain, for two tools.

## Decisions

### 1. Endpoint and transport

- `POST/GET /mcp` on the **API server** (`:8001`), Streamable HTTP transport
  from the SDK. Caddy routes `/mcp` to the core (add it to the `@core`
  matcher), so the public URL is `https://<SITE_ADDRESS>/mcp`.
- Stateless where the SDK allows it (no server-side session needed for two
  pure tools).
- Clients that only speak stdio use the community `mcp-remote` bridge; the
  README shows that config. Rota ships no stdio binary.

### 2. Who may use it

- New column `proxy_users.allow_mcp BOOLEAN NOT NULL DEFAULT false`
  (migration 31). Off for every existing and new user until the admin turns it
  on. Model, repository, create/update requests, `dashboard/lib/types.ts`.
- Dashboard **Users**: an "MCP access" switch in the add/edit dialog and a row
  menu toggle, the same pattern as "Export API". The row/summary shows it the
  way export is shown today.
- Auth: `Authorization: Basic base64(username:password)` of the proxy user.
  The username is the plain user (no target segments). Bearer is not used:
  there are no API keys in Rota.
  - Unknown user, wrong password, disabled user, or `allow_mcp=false`: `401`
    with `WWW-Authenticate: Basic realm="rota-mcp"`. The body does not say
    which.
  - Failed attempts go to a **second instance** of the login limiter
    (`auth_ratelimit.go`) with the same `AUTH_IP_*` settings, per-IP block
    only, no global lockout. Separate from the login's instance, so an agent
    with a wrong password on the admin's own machine never blocks the
    dashboard login, and a blocked dashboard IP is not blocked on `/mcp`
    (builder-check finding; my call).
  - bcrypt per MCP HTTP request is avoided with a short cache of
    (username, sha256(password)) → user, like the proxy's
    `UserAuthMiddleware`, TTL 60 s; changing the password or toggling
    `allow_mcp`/`enabled` takes effect within that minute.

### 3. Tools

Target arguments use Rota's vocabulary only (`country`, `city`, `session`,
`ttl`), validated by `providers.ParseTargetUsername` rules. The tool builds
`<user>-country-..-session-..-ttl-..` and lets the proxy port do the rest.

**`fetch_url`**

| Argument | Type | Notes |
|---|---|---|
| `url` | string, required | `http` or `https` only |
| `country`, `city`, `session`, `ttl` | string, optional | as in the username syntax; `ttl` like `30m` |
| `format` | `markdown` (default) or `raw` | |
| `method` | `GET` (default) or `HEAD` | no request bodies in v3 |
| `headers` | object, optional | extra request headers; `Proxy-Authorization` and hop-by-hop headers are dropped |

- Sends through `http://127.0.0.1:<PROXY_PORT>` with the caller's credentials
  plus target. For `https` URLs this is a CONNECT tunnel, so TLS ends at the
  target site, as for any proxy client.
- Limits: 30 s total timeout, 5 MiB body read; a larger body is truncated and
  the result says so. At most 5 redirects, followed through the proxy.
- Result (text content): a first line with the final URL, status code and
  content type, then the body.
  - `markdown`: HTML (`text/html`, `application/xhtml+xml`) converted to
    Markdown with scripts, styles and nav-like noise the library drops by
    default; other text types (JSON, plain, XML) returned as-is.
  - `raw`: the body as text; binary content types return only the header line
    and "binary content, N bytes".
- Errors map to MCP tool errors (`isError: true`) with the proxy port's own
  message: `400` bad target, `502 no proxy in your pools supports: city`,
  `429` rate limited, upstream failures. A non-2xx response from the target
  site is **not** a tool error: the status is in the first line and the body
  follows.
- SSRF: the fetch always goes through the proxy port, which always uses an
  upstream proxy; Rota never dials the target URL itself. When the user's
  pools hold no proxy, the request fails like on the proxy port.

**`get_proxy`**

| Argument | Type | Notes |
|---|---|---|
| `country`, `city`, `session`, `ttl` | string, optional | validated as above |

- Returns the proxy URL `http://<user>[-target]:<password>@<host>:<port>`,
  plus the same as separate fields (server, username, password) for tools
  that take them apart (Playwright's `proxy` option).
- `<host>:<port>`: `ROTA_PUBLIC_PROXY_ADDR` if set (e.g. `proxy.example.com:8000`),
  else the host of the MCP request (without its port) and `PROXY_PORT`. The
  bundled Caddy setup does not publish `:8000` itself; the README says to set
  `ROTA_PUBLIC_PROXY_ADDR` when the proxy is reached through another name.
- The password returned is the caller's own: the agent sent it in the
  Authorization header, so nothing new is disclosed.

### 4. Usage and logs

- Every `fetch_url` is recorded exactly as a proxy-port request is recorded
  today (proxy, URL, method, status, duration). Usage has no per-user column
  today and Phase 3 adds none (builder-check finding; my call).
- MCP request logs never include the Authorization header, the password, or
  fetched content. One info log per tool call: user, tool, target keys used,
  status, duration.

### 4b. Rate limits (user decision)

Found by the builder check: `proxy_users.requests_per_minute` is stored and
shown, but nothing in `core/internal/proxy` enforces it; the proxy port's only
limiter (`RateLimitMiddleware`) counts per client IP, and every MCP fetch
would come from 127.0.0.1 and share one bucket.

- **Enforce `requests_per_minute` per proxy user on the proxy port**, after
  authentication, keyed by the base username (targets don't split the
  budget). `0` = no limit. Over the limit: `429` with `Retry-After`, plain-text
  body, before any upstream is dialed; on CONNECT, written before the tunnel
  is hijacked (like 407). In memory, per process.
- The IP limiter skips requests whose peer is loopback (`127.0.0.1`, `::1`):
  that is Rota's own MCP hop. `/mcp` applies the same IP limit settings
  (`settings.RateLimit`) to the real caller IP instead (with the existing
  `TRUST_PROXY_HEADERS` rule), before running a tool.
- Release note: users with a `requests_per_minute` value set get `429`s after
  the upgrade where they got none before.

### 5. Examples (`examples/`)

One file each, runnable after setting `ROTA_USER`, `ROTA_PASS` and optionally
`ROTA_PROXY` (default `localhost:8000`). Each shows the same three things:
rotation (two requests, two IPs), a country, a sticky session.

| File | Shows |
|---|---|
| `curl.sh` | the three cases with `curl -x` |
| `python_httpx.py` | httpx with a proxy URL |
| `node_fetch.mjs` | Node 20+ `undici` `ProxyAgent` |
| `playwright.py` | Playwright `proxy` option with a sticky session |
| `scrapy_spider.py` | Scrapy `meta["proxy"]` per request |
| `browser_use.py` | browser-use agent with a Rota country + session |
| `mcp/claude_desktop.json`, `mcp/claude_code.md`, `mcp/cursor.json` | MCP config: direct URL + Basic header, and the `mcp-remote` variant |
| `README.md` | how to run each, prerequisites |

- IP echo endpoint in examples: `https://api.ipify.org?format=json`.
- Freshness: CI runs `bash -n` and `python -m py_compile` / `node --check` on
  the examples (syntax only, no network); no live run in CI. Dependency
  versions are pinned in comments at the top of each file.

### 6. README

- Top: one sentence for who it is for (scrapers and AI agents that need many
  IPs from many providers), then three short blocks: *Rotate* (`curl -x`),
  *Target* (`-country-us-session-abc`), *Give it to an agent* (MCP config).
  The dashboard screenshot moves below them.
- "Use it from your code" section linking every file in `examples/`.
- "AI agents (MCP)" section: enabling MCP access for a user, the two tools,
  their arguments and limits, client configs, `ROTA_PUBLIC_PROXY_ADDR`,
  `mcp-remote`.
- The existing detailed sections stay; only order and the opening change.
- GitHub repo description and topics (`ai-agents`, `mcp`, `web-scraping`):
  proposed text in the PR, applied by the user (repo settings are outside the
  code).

## Constraints

- Schema only via `core/internal/database/migrations.go`; keep
  `dashboard/lib/types.ts` in sync.
- Layering: handler → service → repository; the MCP handler lives in
  `core/internal/api/handlers/` (or `core/internal/mcp/` if the SDK wiring is
  large), tools call a small service, not the DB.
- Provider-neutral: no provider id in MCP code (the Phase 2 guard test covers
  `core/internal/api`).
- Dashboard follows ADR-0003 and antislop (mode: during, this session).
- Swagger: `/mcp` documented as an MCP endpoint (one entry, pointing to the
  README), not each JSON-RPC method.

## Notes for the builder

- For `https` URLs, Go's HTTP client drops the body of a failed CONNECT, so
  the proxy port's own message (`400 invalid country…`, `502 no proxy in your
  pools supports: city`, `429`) is lost. Read it via
  `Transport.OnProxyConnectResponse` or dial the tunnel by hand; the tool
  error must carry that text.
- SSRF limit of the "always through an upstream proxy" rule: a Custom gateway
  or list proxy that points at an internal host is still reachable, as it is
  from the proxy port today. Document it in the README's MCP section; no
  extra guard in v3.

## Left to the builder

- Package layout of the MCP code and the exact SDK API calls.
- Markdown conversion options of the library, beyond dropping scripts/styles.
- The text of tool descriptions shown to agents (must name the arguments,
  limits and that `fetch_url` does not run JavaScript).
- Whether the 60 s auth cache is shared with the proxy's middleware or a
  separate small map.

## Testing

- MCP handler with an in-process SDK client against a test proxy port and a
  fake upstream (the Phase 2 `fakeUpstream` pattern): auth cases (401 each
  way, per-IP limiter counted, global lockout untouched), `allow_mcp=false`,
  target forwarded as username segments, markdown vs raw, truncation, binary,
  non-2xx passthrough, 400/502 as tool errors, rate limit as tool error, no
  credentials in captured logs.
- `get_proxy`: host from request vs `ROTA_PUBLIC_PROXY_ADDR`, target segments,
  validation errors.
- Migration 31 up/down; users API round-trips `allow_mcp`.
- `requests_per_minute`: N+1st request in a minute gets 429 on HTTP and
  CONNECT, per base user across targets, 0 = unlimited; loopback skips the IP
  limiter; `/mcp` applies it to the caller IP.
- Dashboard click-through (Users: switch, row toggle) and a real MCP client
  session (Claude Code or the SDK client) against a local stack.
- Examples: syntax checks in CI; one manual run of each against a local stack
  with a fake gateway, recorded in the session log.
