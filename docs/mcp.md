# AI agents (MCP)

Two tools for agents: fetch a page, or get a proxy for their own browser.

Rota serves the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp`, so an AI agent can fetch pages and get proxies through your pools with a proxy user's own credentials.

1. Go to **Users**, edit the user and turn on **MCP access** (off by default).
2. Add Rota to the agent with the user's credentials as a Basic `Authorization` header. `printf '%s' 'alice:secret' | base64` gives the value after `Basic `.

```bash
# Claude Code
claude mcp add --transport http rota https://rota.example.com/mcp \
  --header "Authorization: Basic $(printf '%s' 'alice:secret' | base64)"
```

Clients that take a URL and headers (Cursor and others) use [`examples/mcp/cursor.json`](../examples/mcp/cursor.json). Clients that only start local programs (Claude Desktop) go through [`mcp-remote`](https://www.npmjs.com/package/mcp-remote): [`examples/mcp/claude_desktop.json`](../examples/mcp/claude_desktop.json).

| Tool | What it does | Arguments |
|---|---|---|
| `fetch_url` | Fetches a page through the user's pools and returns it as text: HTML becomes Markdown, JSON and text come back as they are. The first line gives the final URL, status and content type. | `url`, optional `country`, `city`, `session`, `ttl`, `format` (`markdown` or `raw`), `method` (`GET` or `HEAD`), `headers` |
| `get_proxy` | Returns a proxy URL, plus server, username and password, for the agent's own browser or HTTP client. | optional `country`, `city`, `session`, `ttl` |

- `fetch_url` stops at 30 seconds, 5 MiB (the rest is cut, with a note) and 5 redirects, and it does not run JavaScript; for such pages the agent uses `get_proxy` with a browser.
- Both tools go through the proxy port as the signed-in user, so the user's pools, targeting, `requests_per_minute` and the per-IP rate limit apply. A refusal comes back as a tool error with Rota's own message, e.g. `no proxy in your pools supports: city`. A site's own `404` or `500` is a normal result.
- `get_proxy` answers with the host the agent reached `/mcp` on and `PROXY_PORT`. When agents reach the proxy port at another address, set `ROTA_PUBLIC_PROXY_ADDR=host:port`.
- Wrong credentials get `401`. Failed sign-ins count per IP like dashboard logins (`AUTH_IP_*`), but separately, so they never lock the admin login.
- Rota never connects to the target itself; every fetch leaves through an upstream proxy. A proxy that points at a host inside your network (a list entry or a Custom gateway) can still reach it, as it can from the proxy port. `fetch_url` refuses `localhost` and private, link-local and other non-public IPs, also after a redirect, but the upstream proxy resolves names, so a name that points at a private address is not caught.
