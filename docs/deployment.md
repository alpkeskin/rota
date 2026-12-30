# Deployment

For a first try, use the [quick start](../README.md#quick-start). This page is about everything after it.

## Production Deployment (HTTPS)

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

## Using Docker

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

## Standalone binary (no Docker)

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

## From Source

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

## Architecture

Rota is a monorepo. A single reverse proxy (Caddy) is the only web entry point,
so the browser talks to one origin; the dashboard, API and WebSockets are all
same-origin behind it. Only the proxy port is exposed separately.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../static/architecture-dark.png">
  <img src="../static/architecture.png" alt="Architecture: admin browser → Caddy → dashboard and Go core; core ↔ PostgreSQL (TimescaleDB optional); clients → core :8000 → upstream proxies; core imports proxies from providers and lists">
</picture>

<sub>Diagram sources live in <code>docs/diagrams/</code> (self-contained HTML/SVG, generated with <a href="https://github.com/cathrynlavery/diagram-design">diagram-design</a>).</sub>
