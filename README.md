<div align="center" style="margin-bottom: 20px;">
  <img src="static/rota_logo.png" alt="rota" width="100px">
  <h1 align="center">
  Rota - Proxy Rotation Platform
  </h1>
</div>

<p align="center">
  <a href="https://github.com/alpkeskin/rota/releases"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/release/alpkeskin/rota.svg?size=sm&mode=dark"><img alt="Release" src="https://www.shieldcn.dev/github/release/alpkeskin/rota.svg?size=sm&mode=light"></picture></a>
  <a href="https://github.com/alpkeskin/rota/actions"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/ci/alpkeskin/rota.svg?variant=secondary&size=sm&mode=dark"><img alt="CI" src="https://www.shieldcn.dev/github/ci/alpkeskin/rota.svg?variant=secondary&size=sm&mode=light"></picture></a>
  <a href="https://opensource.org/licenses/Apache-2.0"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/license/alpkeskin/rota.svg?variant=ghost&size=sm&mode=dark"><img alt="License" src="https://www.shieldcn.dev/github/license/alpkeskin/rota.svg?variant=ghost&size=sm&mode=light"></picture></a>
  <a href="https://github.com/alpkeskin/rota/stargazers"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/stars/alpkeskin/rota.svg?variant=secondary&size=sm&mode=dark"><img alt="GitHub stars" src="https://www.shieldcn.dev/github/stars/alpkeskin/rota.svg?variant=secondary&size=sm&mode=light"></picture></a>
  <a href="https://github.com/alpkeskin/rota/commits/main"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/last-commit/alpkeskin/rota.svg?variant=secondary&size=sm&mode=dark"><img alt="Last commit" src="https://www.shieldcn.dev/github/last-commit/alpkeskin/rota.svg?variant=secondary&size=sm&mode=light"></picture></a>
</p>
<p align="center">
  <a href="https://golang.org"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/badge/Go-1.26-00ADD8.svg?logo=go&variant=branded&size=sm&mode=dark"><img alt="Go 1.26" src="https://www.shieldcn.dev/badge/Go-1.26-00ADD8.svg?logo=go&variant=branded&size=sm&mode=light"></picture></a>
  <a href="https://nextjs.org"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/badge/Next.js-16-000000.svg?logo=nextdotjs&variant=branded&size=sm&mode=dark"><img alt="Next.js 16" src="https://www.shieldcn.dev/badge/Next.js-16-000000.svg?logo=nextdotjs&variant=branded&size=sm&mode=light"></picture></a>
  <a href="https://www.timescale.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/badge/PostgreSQL-15%2B%20%7C%20TimescaleDB-336791.svg?logo=postgresql&variant=branded&size=sm&mode=dark"><img alt="PostgreSQL 15+ or TimescaleDB" src="https://www.shieldcn.dev/badge/PostgreSQL-15%2B%20%7C%20TimescaleDB-336791.svg?logo=postgresql&variant=branded&size=sm&mode=light"></picture></a>
  <a href="https://ghcr.io/alpkeskin/rota"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/badge/Container-Docker-2496ED.svg?logo=docker&variant=branded&size=sm&mode=dark"><img alt="Docker" src="https://www.shieldcn.dev/badge/Container-Docker-2496ED.svg?logo=docker&variant=branded&size=sm&mode=light"></picture></a>
</p>


## 🎯 Overview

**Rota** is a self-hosted proxy rotation platform for scrapers and AI agents that need many IPs from many providers. Point your client at one address; Rota spreads the traffic over proxies imported from provider accounts or plain lists, with health checks, pools, per-user routing and a real-time dashboard on PostgreSQL (TimescaleDB optional). One `docker compose up` gives you the proxy on `:8000` and everything else behind a single origin.

**Rotate.** Every request can leave from a different proxy:

```bash
curl -x http://alice:secret@localhost:8000 https://api.ipify.org
```

**Target.** Ask a residential gateway for a country or a sticky IP, in the username ([more](#residential-targeting)):

```bash
curl -x http://alice-country-us-session-abc-ttl-30m:secret@localhost:8000 https://api.ipify.org
```

**Give it to an agent.** Turn on MCP access for a user and add Rota to Claude Code, Cursor or any MCP client ([more](#-ai-agents-mcp)):

```bash
claude mcp add --transport http rota http://localhost/mcp \
  --header "Authorization: Basic $(printf '%s' 'alice:secret' | base64)"
```

More languages and tools: [Use it from your code](#-use-it-from-your-code).

<picture>
  <source media="(prefers-color-scheme: light)" srcset="static/dashboard-light.png">
  <img src="static/dashboard.png" alt="Rota dashboard — overview page">
</picture>

## 💎 Sponsors

<table>
  <tr>
    <td width="200">
      <a href="https://byteful.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship" target="_blank" title="Ethically sourced residential proxy infrastructure powering web scraping and AI agents">
        <img src="static/sponsors/byteful.svg" width="240" alt="Byteful">
      </a>
    </td>
    <td>
    <a href="https://byteful.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship" target="_blank">Byteful</a> supplies ethical residential, mobile, ISP, and datacenter proxies, plus scraping and AI automation tools. Use code ROTA10: 10% off residential proxies.
    </td>
  </tr>
  <tr>
    <td width="200">
      <a href="https://evomi.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship" target="_blank" title="Swiss-quality residential, mobile, datacenter and static residential proxies">
        <picture>
          <source media="(prefers-color-scheme: dark)" srcset="static/sponsors/evomi-dark.svg">
          <img src="static/sponsors/evomi-light.svg" width="200" alt="Evomi">
        </picture>
      </a>
    </td>
    <td>
    <a href="https://evomi.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship" target="_blank">Evomi</a> offers Swiss-quality residential, mobile, datacenter and static residential proxies, plus scraping APIs. Use code ROTA5: 5% off.
    </td>
  </tr>
  <tr>
    <td width="200">
      <a href="https://www.rapidproxy.io/?ref=alpkn" target="_blank" title="90M+ residential IPs across 195+ countries">
        <img src="static/sponsors/rapidproxy.svg" width="200" alt="RapidProxy">
      </a>
    </td>
    <td>
    <a href="https://www.rapidproxy.io/?ref=alpkn" target="_blank">RapidProxy</a> offers 90M+ residential IPs across 195+ countries, starting at $0.55/GB. Enjoy rotating & sticky sessions, HTTP(S)/SOCKS5, flexible geo-targeting, and non-expiring traffic. Use code RAPID10: 10% off.
    </td>
  </tr>
</table>

<i><sub>Do you want to show your ad here? Become a sponsor [here](https://github.com/sponsors/alpkeskin).</sub></i>

---

## ✨ What it does

<table>
<tr>
<td width="50%" valign="top">

**🔄 Proxy engine**
- Random, round-robin, least-connections or time-based rotation
- HTTP, HTTPS, SOCKS4, SOCKS4A, SOCKS5 upstreams
- Pooled keep-alive transports, `splice(2)` tunneling on Linux, batched telemetry
- Health checks, unhealthy-proxy removal, dead-proxy cleanup
- Timeouts, retries, redirects, rate limiting, upstream chaining (Burp, ZAP)

</td>
<td width="50%" valign="top">

**📥 Sources & GeoIP**
- Provider integrations: import from your [Byteful](#integrations) or [Evomi](#integrations) account with an API key, or connect a [RapidProxy](#integrations) sub-account
- Remote `ip:port` lists fetched on a per-source schedule
- Per-source protocol and stale-proxy cleanup
- Country / region / city / ISP via ip-api.com or a local MaxMind DB
- Geo explorer: countries → cities, with proxy counts

</td>
</tr>
<tr>
<td valign="top">

**🗂️ Pools**
- Group proxies by geo, ISP substring or custom tags — mixed freely
- Per-pool rotation: round-robin, random or sticky (N requests per IP)
- Auto or manual membership sync; cron health checks with live progress
- TXT / CSV export and webhook alerts (Slack, Telegram topics, anything)

</td>
<td valign="top">

**👤 Users & routing**
- `http://user:pass@host:8000` — each user gets a main pool + ordered fallbacks
- Automatic failover across the chain, fresh proxy on every retry
- Per-user `requests_per_minute` cap and working-proxy export API
- Residential targeting in the username (`-country-us-session-abc`) and an [MCP endpoint](#-ai-agents-mcp) for AI agents
- All requests, success rates and response times tracked per proxy

</td>
</tr>
<tr>
<td valign="top">

**🔐 Security**
- JWT-protected API; signing key persisted so sessions survive restarts
- Bcrypt admin credentials; a password change signs out every other session
- Locked out? Reset the admin login from `ROTA_ADMIN_PASSWORD` on boot
- Proxy users can only export the pools assigned to them
- Login brute-force protection (per-IP + global), spoof-safe behind a proxy
- WebSocket origin validation

</td>
<td valign="top">

**📊 Dashboard**
- Live overview over WebSocket, response-time and outcome charts
- Every filter, sort, page and tab is in the URL — a screen is a link
- Proxies: tag, test, import `.txt`, export `txt` / `json` / `csv`, bulk edit
- Live log stream, system metrics, settings editable without a restart
- Dense hairline design, light / dark / system, works at 375px

</td>
</tr>
</table>

---

## 🚀 Quick Start

### Using Docker Compose (Recommended)

Everything runs behind a single entry point, so there's just one URL to open and
no API URL to configure.

```bash
# 1. Clone and start — no config file needed
git clone https://github.com/alpkeskin/rota.git
cd rota
docker compose up -d          # or: make up

# 2. Grab the auto-generated admin password from the logs
make password                  # or: docker compose logs rota-core | grep -i password
```

Then open **http://localhost** and log in with user `admin` and the password
from the logs. That's it — the dashboard, API and live logs are all served from
the same origin, so it works the same whether you're on `localhost` or a remote
server's IP.

**What's exposed:**
- 🌐 **Web UI + API**: http://localhost (everything — `/`, `/api`, `/docs`)
- 🔄 **Proxy**: `localhost:8000` (what your clients connect through)

> Leave `ROTA_ADMIN_PASSWORD` unset to get a strong random password on first
> boot (shown in the logs), or set it in `.env` to pick your own. Change it
> anytime via **Settings → Admin account**.

**Forgot the admin password?** Set `ROTA_ADMIN_USER` and `ROTA_ADMIN_PASSWORD`
in `.env` and restart the core: on boot they replace the stored credentials.
Then remove `ROTA_ADMIN_PASSWORD` again, or a password changed in the dashboard
reverts on the next restart.

`make help` lists the shortcuts: `up`, `build`, `down`, `restart`, `logs`, `ps`,
`password`, `dev-core`, `dev-dashboard`.

### Configuration

No `.env` is required — defaults work out of the box. Copy `cp .env.example .env`
only to change something. The common knobs:

| Variable | Default | Description |
|---|---|---|
| `SITE_ADDRESS` | `:80` | Web entry address. Set a domain for automatic HTTPS |
| `ROTA_ADMIN_PASSWORD` | _(random)_ | Admin password; blank → generated & logged on first boot. When set, applied on every boot |
| `ROTA_ADMIN_USER` | `admin` | Dashboard username; applied on every boot together with `ROTA_ADMIN_PASSWORD` |
| `JWT_SECRET` | _(generated, stored in DB)_ | Dashboard session signing key. Leave unset; set only to manage rotation yourself (changing it logs everyone out). Without it, an admin password change rotates the stored key |
| `PROXY_PORT` | `8000` | Host port for the proxy your clients connect to |
| `HTTP_PORT` / `HTTPS_PORT` | `80` / `443` | Web entry ports (Caddy) |
| `DB_PASSWORD` | `rota_password` | Database password |
| `CORS_ALLOWED_ORIGINS` | `*` | API CORS allowlist (irrelevant behind the proxy) |
| `TRUST_PROXY_HEADERS` | `true` | Trust `X-Forwarded-For`/`X-Real-IP` for the login rate limiter. Keep `true` behind the bundled Caddy; set `false` if the API is exposed directly |
| `LOG_LEVEL` | `info` | Log verbosity: `debug`, `info`, `warn`, `error`. The Logs page stores proxy lines at this level and above, so successful requests show only at `debug` |

See `.env.example` for the full list including auth brute-force protection.

> **Note**: while `ROTA_ADMIN_PASSWORD` is set, it overrides the stored admin
> credentials on every start. Unset it to manage them from **Settings → Admin account**.

> **Note**: the `./data` directory stores MaxMind `.mmdb` files (GeoIP
> provider) and must be writable by the core container, which runs as uid
> 1000. It is committed with a `.gitkeep` so it exists with your ownership
> before the first `docker compose up`; if you created it manually (or Docker
> created it as root), fix ownership with `chown 1000:1000 data` — otherwise
> the MMDB download fails with a permission error.

### Production Deployment (HTTPS)

Point a domain at the server and set one variable — Caddy obtains and renews a
TLS certificate automatically:

```bash
# .env
SITE_ADDRESS=rota.example.com
DB_PASSWORD=a-strong-random-password
```

The admin password is generated on first boot (`make password` prints it).

```bash
docker compose up -d --build
```

Everything is then served over HTTPS at `https://rota.example.com` — no separate
API host, no dashboard rebuild when the domain changes.

### Using Docker

Both services are published to GitHub Container Registry on every release:

| Image | What it is |
|---|---|
| `ghcr.io/alpkeskin/rota` | Core — proxy server (`:8000`) + REST API (`:8001`) |
| `ghcr.io/alpkeskin/rota-dashboard` | Next.js dashboard (`:3000`), meant to sit behind a reverse proxy that forwards `/api`, `/ws` and `/docs` to the core (see `Caddyfile`) |

Run the core on its own:

```bash
# Pull from GitHub Container Registry
docker pull ghcr.io/alpkeskin/rota:latest

# Run with basic configuration
docker run -d \
  --name rota-core \
  -p 8000:8000 \
  -p 8001:8001 \
  -e DB_HOST=your-db-host \
  -e DB_USER=rota \
  -e DB_PASSWORD=your-password \
  ghcr.io/alpkeskin/rota:latest
```

### Standalone binary (no Docker)

Every release ships the core as a single static binary for Linux (amd64, arm64),
macOS (arm64, amd64) and Windows (amd64) — see the
[releases page](https://github.com/alpkeskin/rota/releases). It runs the proxy
(`:8000`) and the REST API (`:8001`, Swagger UI at `/docs`); the web dashboard
is not included, so you manage proxies, pools and users through the API.

It still needs a database: **PostgreSQL 15+** works as is, and
**TimescaleDB** is used automatically when the extension is available
(hypertables, compression, retention policies). Install either natively or point
it at any existing instance. On plain PostgreSQL old request logs are deleted
by the cleanup job and the compression setting is hidden.

```bash
# 1. Unpack the archive for your platform, then put the DB connection next to it
cp .env.example .env        # set DB_HOST / DB_USER / DB_PASSWORD / DB_NAME (+ ROTA_ADMIN_PASSWORD)

# 2. Run — .env is read from the working directory; real env vars take precedence
./rota                      # Windows: rota.exe

# 3. Use it
curl -x http://localhost:8000 https://api.ipify.org
open http://localhost:8001/docs
```

`checksums.txt` on the release lists the SHA-256 of every archive.

### From Source

```bash
# Prerequisites: Go 1.26.12+, Node.js 20+, pnpm, and PostgreSQL 15+ (or TimescaleDB) reachable

# Clone the repository
git clone https://github.com/alpkeskin/rota.git
cd rota

# Start the Go core (serves API on :8001, proxy on :8000)
make dev-core            # or: cd core && go run ./cmd/server

# In a second terminal, start the dashboard.
# Dev runs on separate ports, so point the browser at the core directly:
cd dashboard
cp .env.local.example .env.local     # sets NEXT_PUBLIC_API_URL=http://localhost:8001
make -C .. dev-dashboard             # or: pnpm install && pnpm dev
```

> The DB connection and admin credentials come from the same environment
> variables as the Docker setup (see `.env.example`).

### Testing the Proxy

```bash
# Route traffic through Rota proxy
curl -x http://localhost:8000 https://api.ipify.org?format=json

# Per-user pool routing (after creating a Proxy User in the dashboard)
curl -x http://myuser:mypassword@localhost:8000 https://api.ipify.org?format=json

# Using environment variables
export HTTP_PROXY=http://localhost:8000
export HTTPS_PROXY=http://localhost:8000
curl https://api.ipify.org?format=json
```

---

## 📚 API Documentation

### Interactive API Documentation (Swagger)

Rota provides interactive API documentation. Once the stack is running, you can access it at:

```
http://localhost/docs
```

The docs interface allows you to:
- 📖 Browse all available API endpoints
- 🧪 Test API requests directly from your browser
- 📝 View request/response schemas
- 🔍 Explore authentication requirements

**Quick Access:**
- **API docs**: http://localhost/docs
- **OpenAPI Spec**: http://localhost/api/v1/swagger.json

---

## 🏗️ Architecture

Rota is a monorepo. A single reverse proxy (Caddy) is the only web entry point,
so the browser talks to one origin; the dashboard, API and WebSockets are all
same-origin behind it. Only the proxy port is exposed separately.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/architecture-dark.png">
  <img src="static/architecture.png" alt="Architecture: admin browser → Caddy → dashboard and Go core; core ↔ PostgreSQL (TimescaleDB optional); clients → core :8000 → upstream proxies; core imports proxies from providers and lists">
</picture>

<sub>Diagram sources live in <code>docs/diagrams/</code> (self-contained HTML/SVG, generated with <a href="https://github.com/cathrynlavery/diagram-design">diagram-design</a>).</sub>

---

### Rotation Strategies

- **Random**: Select a random proxy for each request
- **Round Robin**: Distribute requests evenly across all proxies
- **Least Connections**: Route to the proxy with fewest active connections
- **Time-Based**: Rotate proxies at fixed intervals

---

## 🐳 Deployment

### Production Deployment

#### Using Docker Compose

```bash
# Production configuration
docker compose -f docker-compose.yml up -d

# Enable auto-restart
docker compose up -d --restart=unless-stopped
```

---

## 🗂️ Proxy Sources & Pools

### How Proxy Sources work

1. Go to **Sources** in the dashboard
2. Add a URL pointing to a plain-text proxy list (one `ip:port` per line)
3. Choose the protocol and refresh interval
4. Pick **Fetch now** from the row menu or wait for the scheduler

The system will:
- Download and parse the list
- Upsert proxies into the database (duplicates ignored)
- Automatically look up GeoIP data for every new proxy
- Re-sync all pools that have `Auto-sync` enabled

### Integrations

Rota can import proxies straight from a provider's account, with no list URL
needed. In **Sources**, click **Add source** and pick the provider as **Type**:
the form shows that provider's fields. API keys are write-only. The API returns
them masked, and leaving them empty on edit keeps the stored ones.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/integrations-dark.png">
  <img src="static/integrations.png" alt="Add source dialog with Byteful selected: sponsor note, API key fields, proxy types and protocol" width="720">
</picture>

| Provider | Proxy types | Notes |
|---|---|---|
| [Byteful](https://byteful.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship) 💎 | ISP, datacenter, residential, mobile | Targeting and balance. See below. Code ROTA10: 10% off residential |
| [Evomi](https://evomi.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship) 💎 | Residential (premium, core), mobile, datacenter, static residential | Targeting and balance. See below. Code ROTA5: 5% off |
| [RapidProxy](https://www.rapidproxy.io/?ref=alpkn) 💎 | Rotating residential | Targeting. See below. Code RAPID10: 10% off |
| Custom gateway | Any provider's residential gateway | Targeting through templates, no code. See [Residential targeting](#residential-targeting) |

**Byteful**

- Keys: create an API key pair under **Developer → API keys**.
- **ISP / Datacenter:** every proxy on your account is imported with its own
  IP.
- **Residential / Mobile:** one rotating gateway entry each, on
  `residential.byteful.com` and `mobile.byteful.com` (host and port come from
  the API). Byteful picks a new exit IP per request, optionally limited to one
  country. Clients can ask for a country, city or sticky session per request
  (see [Residential targeting](#residential-targeting)). The gateways are
  hostnames, so GeoIP gives them no country: add them to pools by hand or by
  tag.
- **Balance:** the source row shows credit, residential and mobile traffic left
  and ISP/datacenter plan expiry, read every 15 minutes (**⌄ → Refresh
  balance** reads it now). The credit is shown without a currency, because the
  Byteful API does not name one.

**Evomi**

- Key: copy your API key from **Settings → API**.
- **Residential / Mobile / Datacenter:** one rotating gateway entry per
  product (`premium-residential.evomi.com`, `core-residential.evomi.com`,
  `mp.evomi.com`, `dcp.evomi.com`; credentials and ports come from the API).
  Evomi picks a new exit IP per request, optionally limited to one country.
  Clients can ask for a country, city or sticky session per request (see
  [Residential targeting](#residential-targeting)); session ids outside
  Evomi's 6 to 10 characters are hashed, and the session lifetime is capped
  at 24 hours. Add the gateways to pools by hand or by tag, as GeoIP gives
  hostnames no country.
- **Static residential:** every rented IP is imported with its own address
  on its gateway server.
- **Balance:** the source row shows traffic left per product and the static
  residential plan expiry.

**RapidProxy**

- Credentials: create a sub-account under **Rotating Residential Proxies → Use
  Proxy → Sub-account list** and enter its username and password, not your
  login email.
- **Residential:** one rotating gateway entry on the server you choose
  (`us`, `eu` or `as.rapidproxy.io:5001`, HTTP or SOCKS5), optionally limited
  to one country. Clients can ask for a country, city or sticky session per
  request (see [Residential targeting](#residential-targeting)). RapidProxy may
  answer a city request from somewhere nearby or elsewhere in the country.
  Session ids that aren't 8 digits are hashed, and a session lasts 10 minutes unless the
  client sets a `ttl`, up to 3 hours. Add the gateway to pools by hand or by
  tag, as GeoIP gives hostnames no country.
- **Balance:** not shown; check your traffic in the RapidProxy dashboard.

Each gateway address belongs to one source: adding a second source for the
same gateway, from any provider, is refused with the name of the source that
holds it.

**Low-balance alerts.** For providers that report a balance, **⌄ → Balance
alerts…** sets a threshold per figure (credit, GB left, days to plan expiry)
and a webhook, the same as pool alerts: Slack-style JSON, or Telegram's
`sendMessage` URL for a generated text. A failed balance check never fires an
alert.

Every provider is listed on the **Integrations** page, with what it supports
and how many sources use it. **Connect** opens **Add source** with the
provider chosen.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/integrations-page-dark.png">
  <img src="static/integrations-page.png" alt="Integrations page: Byteful (sponsor, targeting and balance, connected to one source) and Custom gateway (targeting), each with a Connect button" width="720">
</picture>

**Are you a proxy provider?** An integration is one Go file (plus an SVG logo
for sponsors), with no dashboard code. See [docs/providers.md](docs/providers.md) and open a
PR.

### Geo Distribution & Pools

After proxies are geolocated, open the **Pools → Geo distribution** tab:

- Browse all proxy-holding countries; click a country to expand cities
- Check individual countries or cities; mix them freely
- Click **Create Pool from selection** — the pool is created and filled instantly

Pools also support **ISP filters** (substring match, OR logic) and **tag filters** (AND logic — proxy must carry all specified tags). Combine geo + ISP + tags in any combination.

#### Pool Sync Modes

| Mode | Behaviour |
|------|-----------|
| `auto` | Pool membership is rebuilt automatically after every proxy import or geo-enrichment |
| `manual` | Membership only changes when you press **Sync** — useful for curated pools |

#### Exporting a Pool

```bash
# Plain text — one protocol://ip:port per line
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost/api/v1/pools/{id}/export?format=txt" -o pool.txt

# CSV — with status, geo, ISP, success rate
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost/api/v1/pools/{id}/export?format=csv" -o pool.csv
```

#### Webhook Alerts

Add an alert rule to a pool to be notified when the active proxy count drops below a threshold:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  "http://localhost/api/v1/pools/{id}/alert-rules" \
  -d '{
    "enabled": true,
    "min_active_proxies": 10,
    "webhook_url": "https://hooks.slack.com/...",
    "cooldown_minutes": 30
  }'
```

Payload sent to the webhook:
```json
{
  "event": "pool.degraded",
  "pool_id": 1,
  "pool_name": "US Residential",
  "active_proxies": 3,
  "total_proxies": 50,
  "threshold": 10,
  "fired_at": "2026-04-02T04:30:00Z"
}
```

##### Telegram alerts (group topics)

Any other URL receives the generic JSON payload above. When the webhook host is
`api.telegram.org`, Rota instead calls the Telegram Bot API `sendMessage` method
and **generates the message text for you** — so you don't need a `text=`
parameter. To alert a topic inside a group:

1. Create a bot with [@BotFather](https://t.me/BotFather) and copy its token.
2. Add the bot to your group and give it permission to post in the topic.
3. Find the group's numeric `chat_id` (a negative number, e.g. `-1001234567890`)
   and the topic's `message_thread_id`.
4. Set the alert rule's **Webhook URL** to:

```
https://api.telegram.org/bot<TOKEN>/sendMessage?chat_id=<-100...>&message_thread_id=<topic_id>
```

- `message_thread_id` is optional — omit it to post to the group's main channel.
- The `bot` prefix on the token is required by Telegram; Rota adds it
  automatically if you leave it out.
- `webhook_method` is ignored for Telegram (always `POST`).

The delivered message looks like:

```
🔴 Rota pool alert
Pool: US Residential (#1)
Active proxies: 8 / 9
Threshold: 9
```

### Per-User Routing

1. Create pools for each location/use-case
2. Go to **Users**, click **Add user**
3. Set a main pool and optional fallback pools (in priority order)
4. Configure max retries across the chain and an optional `requests_per_minute` cap: past it, the proxy answers `429` with `Retry-After` until the last minute has room again (targets of one user share the cap)

Users connect as:
```
http://username:password@your-proxy-host:8000
```

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/routing-dark.png">
  <img src="static/routing.png" alt="Flowchart: request on :8000 → with credentials use the user's main pool, fall back to the next pool when none is alive, forward via a proxy, retry with a fresh proxy until it answers; without credentials use global rotation" width="640">
</picture>

If the main pool has no live IPs the request automatically cascades to the next fallback pool; each retry picks a fresh proxy and skips the ones that already failed.

#### Exporting a user's working proxies

Turn on **Export API** for the user, then fetch the alive proxies of their main pool (or one of their fallback pools) with the user's own credentials — handy for tools that want a raw list instead of routing through Rota:

```bash
# One proxy per line; default = the user's main pool, raw address[:user:pass]
curl "http://localhost/api/v1/proxy-users/export-working-proxies?username=myuser&password=mypassword"

# A specific pool, capped, as protocol://[user:pass@]address
curl "http://localhost/api/v1/proxy-users/export-working-proxies?username=myuser&password=mypassword&pool=US%20Residential&count=50&format=url"
```

Asking for a pool that is not assigned to the user returns `403`. The dashboard builds this link for you from the row menu (**Users → ⌄ → Export link**). The password travels in the query string, so keep such links private.

### Residential targeting

A proxy user can ask a residential gateway for a location or a sticky session
by adding Rota's keys to its username. The same syntax works for every
provider; Rota rewrites it into the provider's own format.

```bash
# US exit, same IP for 30 minutes
curl -x http://scraper-01-country-us-session-abc123-ttl-30m:pass@localhost:8000 https://api.ipify.org
```

| Key | Value | Example |
|---|---|---|
| `country` | two-letter country code | `-country-de` |
| `city` | `a-z`, `0-9` and `_`; needs `country` | `-country-us-city-new_york` |
| `session` | 1 to 64 letters or digits; the same value keeps the same exit | `-session-abc123` |
| `ttl` | how long the session lasts, `30m` or `2h`; needs `session` | `-ttl-30m` |

- Keys can come in any order after the username. New proxy-user names can't
  contain `-country-`, `-city-`, `-session-` or `-ttl-`; users that existed
  before keep working, but can't use targeting.
- Rota only sends a targeted request to proxies whose provider supports every
  key asked for. Plain list proxies are never used for it.
- **Pool defaults:** a pool's **Residential targeting** section sets a default
  country, city or sticky session for everyone who uses it. A country in the
  username replaces the pool's country and city together; a session in the
  username replaces the pool's sticky session. Sticky pools give each user
  their own session, kept for the chosen minutes. Changes reach connected
  users within a minute.

| Response | When |
|---|---|
| `400` | the target is malformed, e.g. `-country-usa` or `-city-` without a country |
| `407` | the username or password is wrong |
| `502` | no proxy in the user's pools supports it, e.g. `no proxy in your pools supports: city` |

**Custom gateway.** Any provider's rotating gateway works without code: add a
source of type **Custom gateway** with the gateway address and credentials, and
describe how the provider reads a target. Parts in `[ ]` are left out when the
request doesn't set them.

```text
# Targeting in the username
{username}[-country-{country}][-city-{city}][-session-{session}][-sesstime-{ttl_minutes}]

# Targeting in the password
{password}[_country-{country}][_session-{session}][_lifetime-{ttl_minutes}m]
```

The form previews the result for a sample request while you type. The
placeholders a template uses are the keys that gateway supports.

## 💻 Use it from your code

Rota is a plain HTTP proxy, so anything that takes a proxy URL works. The [`examples/`](examples/) folder has one runnable file per tool, each showing rotation, a country and a sticky session:

| File | Tool |
|---|---|
| [`curl.sh`](examples/curl.sh) | curl |
| [`python_httpx.py`](examples/python_httpx.py) | Python httpx |
| [`node_fetch.mjs`](examples/node_fetch.mjs) | Node fetch with undici `ProxyAgent` |
| [`playwright.py`](examples/playwright.py) | Playwright, a real browser for sites that need JavaScript |
| [`scrapy_spider.py`](examples/scrapy_spider.py) | Scrapy, a proxy per request |

Set `ROTA_USER`, `ROTA_PASS` and optionally `ROTA_PROXY` (default `localhost:8000`), then run the file. Install commands and pinned versions are in [`examples/README.md`](examples/README.md). Put passwords with `@` or `:` through URL encoding (`p%40ss`) when they go into a proxy URL.

## 🤖 AI agents (MCP)

Rota serves the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp`, so an AI agent can fetch pages and get proxies through your pools with a proxy user's own credentials.

1. Go to **Users**, edit the user and turn on **MCP access** (off by default).
2. Add Rota to the agent with the user's credentials as a Basic `Authorization` header. `printf '%s' 'alice:secret' | base64` gives the value after `Basic `.

```bash
# Claude Code
claude mcp add --transport http rota https://rota.example.com/mcp \
  --header "Authorization: Basic $(printf '%s' 'alice:secret' | base64)"
```

Clients that take a URL and headers (Cursor and others) use [`examples/mcp/cursor.json`](examples/mcp/cursor.json). Clients that only start local programs (Claude Desktop) go through [`mcp-remote`](https://www.npmjs.com/package/mcp-remote): [`examples/mcp/claude_desktop.json`](examples/mcp/claude_desktop.json).

| Tool | What it does | Arguments |
|---|---|---|
| `fetch_url` | Fetches a page through the user's pools and returns it as text: HTML becomes Markdown, JSON and text come back as they are. The first line gives the final URL, status and content type. | `url`, optional `country`, `city`, `session`, `ttl`, `format` (`markdown` or `raw`), `method` (`GET` or `HEAD`), `headers` |
| `get_proxy` | Returns a proxy URL, plus server, username and password, for the agent's own browser or HTTP client. | optional `country`, `city`, `session`, `ttl` |

- `fetch_url` stops at 30 seconds, 5 MiB (the rest is cut, with a note) and 5 redirects, and it does not run JavaScript; for such pages the agent uses `get_proxy` with a browser.
- Both tools go through the proxy port as the signed-in user, so the user's pools, targeting, `requests_per_minute` and the per-IP rate limit apply. A refusal comes back as a tool error with Rota's own message, e.g. `no proxy in your pools supports: city`. A site's own `404` or `500` is a normal result.
- `get_proxy` answers with the host the agent reached `/mcp` on and `PROXY_PORT`. When agents reach the proxy port at another address, set `ROTA_PUBLIC_PROXY_ADDR=host:port`.
- Wrong credentials get `401`. Failed sign-ins count per IP like dashboard logins (`AUTH_IP_*`), but separately, so they never lock the admin login.
- Rota never connects to the target itself; every fetch leaves through an upstream proxy. A proxy that points at a host inside your network (a list entry or a Custom gateway) can still reach it, as it can from the proxy port. `fetch_url` refuses `localhost` and private, link-local and other non-public IPs, also after a redirect, but the upstream proxy resolves names, so a name that points at a private address is not caught.

---

## 🔐 API Authentication

All API endpoints require a JWT bearer token obtained from `POST /api/v1/auth/login`.

```bash
# Login
TOKEN=$(curl -s -X POST http://localhost/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"yourpassword"}' | jq -r '.token')

# Use token
curl -H "Authorization: Bearer $TOKEN" http://localhost/api/v1/proxies
```

Public endpoints (no token required):
- `GET /health`
- `POST /api/v1/auth/login`
- `/mcp`, signed in with a proxy user's credentials instead (see [AI agents (MCP)](#-ai-agents-mcp))

### Brute-Force Protection

The login endpoint has two independent rate-limit mechanisms:

| Mechanism | Trigger | Response |
|-----------|---------|----------|
| **Per-IP block** | ≥ `AUTH_IP_MAX_ATTEMPTS` failed attempts from one IP within `AUTH_IP_WINDOW_MINUTES` minutes | `429` — IP blocked for `AUTH_IP_BLOCK_MINUTES` minutes |
| **Global lockout** | ≥ `AUTH_GLOBAL_MAX_PER_MINUTE` total attempts per minute across all IPs | `429` — login disabled for everyone for `AUTH_GLOBAL_LOCKOUT_MINUTES` minute(s) |

Both responses include a `Retry-After` header. All thresholds are configurable via `.env`.

> **Behind a reverse proxy?** Per-IP tracking uses the socket peer address by
> default. Set `TRUST_PROXY_HEADERS=true` (the default in the bundled Caddy
> setup) so the real client IP is read from `X-Forwarded-For` instead of the
> proxy's address. Leave it `false` when the API is exposed directly, otherwise
> a client could forge the header to dodge the per-IP block.

The dashboard automatically redirects to the login page with a *"Session expired"* message when a `401` response is received.

---

## 🤝 Contributing

Contributions are welcome! We appreciate meaningful contributions that add value to the project.

### How to Contribute

1. **Fork the repository**
2. **Create a feature branch**: `git checkout -b feature/amazing-feature`
3. **Make your changes**
4. **Commit your changes**: `git commit -m 'Add amazing feature'`
5. **Push to the branch**: `git push origin feature/amazing-feature`
6. **Open a Pull Request**

### Contribution Guidelines

- Write clear, descriptive commit messages
- Add tests for new features
- Update documentation as needed
- Follow existing code style and conventions
- Ensure all tests pass before submitting PR
- One feature/fix per pull request

**Note**: Pull requests that do not contribute significant improvements or fixes will not be accepted.

### Development Workflow

```bash
# 1. Create feature branch
git checkout -b feature/my-feature

# 2. Make changes and test
make test

# 3. Commit changes
git add .
git commit -m "feat: add my feature"

# 4. Push and create PR
git push origin feature/my-feature
```

---

## 📝 License

This project is licensed under the Apache License 2.0 - see the [LICENSE](LICENSE) file for details.

---

<div align="center">
  <p>
    <sub>Built with ❤️ by <a href="https://github.com/alpkeskin">Alp Keskin</a></sub>
  </p>
  <p>
    <sub>⭐ Star this repository if you find it useful!</sub>
  </p>
</div>
