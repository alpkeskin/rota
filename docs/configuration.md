# Configuration

Settings that are read from the environment. Everything else is on the **Settings** page of the dashboard.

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

## Forgot the admin password?

Set `ROTA_ADMIN_USER` and `ROTA_ADMIN_PASSWORD`
in `.env` and restart the core: on boot they replace the stored credentials.
Then remove `ROTA_ADMIN_PASSWORD` again, or a password changed in the dashboard
reverts on the next restart.
