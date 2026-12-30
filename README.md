<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="static/brand/logo-dark.svg">
    <img src="static/brand/logo-light.svg" alt="Rota" height="56">
  </picture>
</p>

<h1 align="center">Keep your scrapers running</h1>

<p align="center">
  Rota is a self-hosted proxy rotator. Add proxies from any provider or list and point your scraper at one address. It rotates them, checks your pools on a schedule and tries another proxy when a connection fails.
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#integrations">Integrations</a> ·
  <a href="#ai-agents-mcp">AI agents</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="docs/from-scrapoxy.md">Moving from Scrapoxy</a>
</p>

<p align="center">
  <a href="https://github.com/alpkeskin/rota/releases"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/release/alpkeskin/rota.svg?size=sm&mode=dark"><img alt="Release" src="https://www.shieldcn.dev/github/release/alpkeskin/rota.svg?size=sm&mode=light"></picture></a>
  <a href="https://opensource.org/licenses/Apache-2.0"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/license/alpkeskin/rota.svg?variant=ghost&size=sm&mode=dark"><img alt="License" src="https://www.shieldcn.dev/github/license/alpkeskin/rota.svg?variant=ghost&size=sm&mode=light"></picture></a>
  <a href="https://github.com/alpkeskin/rota/commits/main"><picture><source media="(prefers-color-scheme: dark)" srcset="https://www.shieldcn.dev/github/last-commit/alpkeskin/rota.svg?variant=secondary&size=sm&mode=dark"><img alt="Last commit" src="https://www.shieldcn.dev/github/last-commit/alpkeskin/rota.svg?variant=secondary&size=sm&mode=light"></picture></a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/brand/route-dark.svg">
  <img src="static/brand/route-light.svg" alt="A globe with routes from one point to proxies around the world. One proxy is dead, so its request leaves through the next one." width="100%">
</picture>

## See it happen

```bash
git clone https://github.com/alpkeskin/rota.git && cd rota
make demo
```

```
100 requests, 5 proxies. Two proxies die at request 41.

  Straight to the proxies, in turn  ███████████████████        76 of 100 completed
  Through Rota                      █████████████████████████  100 of 100 completed
```

<sub>The output of a real run. The proxies and the site are local, nothing leaves your machine, and the containers are removed at the end. The first line is a client that takes the proxies in turn and does not retry.</sub>

## Sponsors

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

## What you get

- **One address for every proxy.** HTTP, HTTPS, SOCKS4, SOCKS4A and SOCKS5 proxies behind `:8000`, with [random, round robin, least used or time-based](docs/sources-and-pools.md#rotation-strategies) rotation.
- **Provider accounts and lists.** Connect Byteful, Evomi or RapidProxy, any other rotating gateway, or a list that is fetched on a schedule.
- **[Pools](docs/sources-and-pools.md#geo-distribution--pools)** by country, city, ISP, protocol or tag, with health checks on a schedule and [alerts](docs/alerts.md) to Telegram or a webhook.
- **[Users](docs/sources-and-pools.md#per-user-routing)** with their own main pool, fallback pools and request limit.
- **[A country, a city or a sticky IP](docs/targeting.md)** per request, written into the username.
- **[An MCP server](docs/mcp.md)** for AI agents.
- **A dashboard and a [REST API](docs/api.md)** with live logs, success rates and response times.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/dashboard.png">
  <img src="static/dashboard-light.png" alt="Rota dashboard, overview page">
</picture>

## Quick start

```bash
git clone https://github.com/alpkeskin/rota.git && cd rota
docker compose up -d
make password        # prints the generated admin password
```

Open <http://localhost> and sign in as `admin`. Add proxies under **Sources**, then send a request:

```bash
curl -x http://localhost:8000 https://api.ipify.org
```

**Until you add a user or turn on authentication, anyone who can reach port 8000 can use your proxies.** On a server, close that port to strangers first.

No Docker? There is a [single binary](docs/deployment.md#standalone-binary-no-docker). It needs PostgreSQL 15 or newer; TimescaleDB is optional. For HTTPS on your own domain, see [Deployment](docs/deployment.md).

## Use it

Rota is a plain HTTP proxy, so anything that takes a proxy URL works. With a user, the request goes through that user's pools:

```bash
curl -x http://alice:secret@localhost:8000 https://api.ipify.org
```

There are runnable examples for [curl](examples/curl.sh), [Python httpx](examples/python_httpx.py), [Node fetch](examples/node_fetch.mjs), [Playwright](examples/playwright.py) and [Scrapy](examples/scrapy_spider.py). A password with `@` or `:` has to be URL-encoded (`p%40ss`).

### Residential targeting

Ask for a country or keep the same exit IP, in the username. It works with every provider that supports it:

```bash
curl -x http://alice-country-us-session-abc-ttl-30m:secret@localhost:8000 https://api.ipify.org
```

All keys, pool defaults and the templates for a custom gateway are under [Residential targeting](docs/targeting.md).

### Integrations

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="static/integrations-page-dark.png">
  <img src="static/integrations-page.png" alt="Integrations page: providers with what they support and a Connect button" width="720">
</picture>

| Provider | Proxy types | Targeting | Balance |
|---|---|---|---|
| [Byteful](docs/sources-and-pools.md#integrations) | ISP, datacenter, residential, mobile | Yes | Yes |
| [Evomi](docs/sources-and-pools.md#integrations) | Residential, mobile, datacenter, static residential | Yes | Yes |
| [RapidProxy](docs/sources-and-pools.md#integrations) | Rotating residential | Yes | No |
| [Custom gateway](docs/targeting.md#custom-gateway) | Any provider's rotating gateway | Through a template | No |

Are you a provider? An integration is [one Go file](docs/providers.md).

### AI agents (MCP)

<a id="-ai-agents-mcp"></a>

Turn on **MCP access** for a user and add Rota to Claude Code, Cursor or another MCP client. The agent can fetch pages through your pools or get a proxy for its own browser:

```bash
claude mcp add --transport http rota http://localhost/mcp \
  --header "Authorization: Basic $(printf '%s' 'alice:secret' | base64)"
```

Tools, limits and other clients are under [AI agents](docs/mcp.md).

## What Rota does not do

- **Sell proxies.** You bring your own.
- **Get around blocks.** It tries another proxy when a connection fails, not when a site answers `403`. Over HTTPS it cannot even see that answer.
- **Switch proxies in every mode.** Time-based rotation and sticky pools with a high count can stay on a proxy that just failed ([details](docs/sources-and-pools.md#rotation-strategies)).
- **Check every proxy by itself.** Health checks on a schedule run for pools that have them turned on.
- **Repeat a request whose body was already sent**, because the site may have acted on it.

## Documentation

| Page | What is in it |
|---|---|
| [Sources, pools and users](docs/sources-and-pools.md) | Providers, lists, pools, routing per user, rotation |
| [Residential targeting](docs/targeting.md) | Country, city and sticky sessions |
| [AI agents (MCP)](docs/mcp.md) | Tools, limits, client setup |
| [Alerts](docs/alerts.md) | Webhooks, Telegram |
| [Configuration](docs/configuration.md) | Environment variables, lost admin password |
| [Deployment](docs/deployment.md) | HTTPS, images, binary, from source, architecture |
| [REST API](docs/api.md) | Authentication, reference, sign-in limits |
| [Moving from Scrapoxy](docs/from-scrapoxy.md) | What carries over and what does not |
| [Adding a provider](docs/providers.md) | For proxy providers and contributors |

Contributions are welcome; start with [CONTRIBUTING.md](CONTRIBUTING.md). Rota is licensed under [Apache-2.0](LICENSE) and built by [Alp Keskin](https://github.com/alpkeskin).
