# Rota examples

Each script sends traffic through Rota's proxy port and shows the same three things:

- **Rotation:** two plain requests, which may leave from two different IPs.
- **A country:** `alice-country-us` asks for an exit in the US.
- **A sticky session:** `alice-session-<id>-ttl-10m` keeps one exit IP for 10 minutes.

Country and session only work through pools that contain a residential gateway that supports them (Byteful, Evomi, RapidProxy, or a Custom gateway with a matching template). See [Residential targeting](../README.md#residential-targeting). Plain proxy lists still rotate, but a targeted request through them gets a `502` that names the missing key.

## Before you run

1. Create a proxy user in the dashboard (**Users → Add user**) and give it a main pool.
2. Set its credentials:

```bash
export ROTA_USER=alice
export ROTA_PASS='secret'
export ROTA_PROXY=localhost:8000   # optional, this is the default
```

Every script asks `https://api.ipify.org` for the exit IP. Versions are pinned at the top of each file.

| File | What it uses | Install |
|---|---|---|
| [`curl.sh`](curl.sh) | `curl --proxy` | nothing |
| [`python_httpx.py`](python_httpx.py) | httpx with a proxy URL | `pip install httpx==0.29.0` |
| [`node_fetch.mjs`](node_fetch.mjs) | undici `ProxyAgent` (Node 20+) | `npm install undici@8.14.1` |
| [`playwright.py`](playwright.py) | a real browser on one sticky US IP, for sites that need JavaScript | `pip install playwright==1.66.0 && playwright install chromium` |
| [`scrapy_spider.py`](scrapy_spider.py) | Scrapy, a proxy per request in `meta["proxy"]` | `pip install scrapy==2.20.0` |

## AI agents (MCP)

Rota serves an MCP endpoint at `/mcp` for proxy users with **MCP access** turned on. Agents get two tools: `fetch_url` (a page as Markdown, through your pools) and `get_proxy` (a proxy URL for their own browser or HTTP client). Sign in with the user's credentials as a Basic `Authorization` header; `printf '%s' 'alice:secret' | base64` gives the value after `Basic `.

| File | Client |
|---|---|
| [`mcp/claude_code.md`](mcp/claude_code.md) | Claude Code (`claude mcp add --transport http`) |
| [`mcp/cursor.json`](mcp/cursor.json) | Cursor and other clients that take a URL and headers |
| [`mcp/claude_desktop.json`](mcp/claude_desktop.json) | Claude Desktop and other stdio-only clients, through `mcp-remote` |

Replace `https://rota.example.com` with your Rota address (the dashboard's address when you run the bundled Caddy).

**browser-use:** version 1.0 cannot send a local browser through a proxy yet (its own docs: "`Browser('chromium')` has no proxy yet"). Until it can, give the agent Rota through MCP, or drive the browser yourself as in `playwright.py`.
