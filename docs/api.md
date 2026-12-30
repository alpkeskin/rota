# REST API

Everything the dashboard does goes through this API.

## Reference

With the stack running, open <http://localhost/docs> to browse every endpoint with its schemas and try requests from the browser. The OpenAPI file is at `http://localhost/api/v1/swagger.json`.

## Authentication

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
- `/mcp`, signed in with a proxy user's credentials instead (see [AI agents (MCP)](mcp.md))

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
