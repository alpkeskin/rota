# Moving from Scrapoxy

Scrapoxy [was discontinued on February 6, 2026](https://scrapoxy.io). Its author says that the images were removed from the public registries, and advises everyone without a support contract to migrate. Rota covers part of what it did. This page says which part, so you can decide before you install anything.

Statements about Scrapoxy come from its [last README before the shutdown](https://github.com/scrapoxy/scrapoxy/blob/4d530c7905f09a9dcf9408f9c802e6de3555907e/README.md), read on 2026-12-30.

## What carries over

| In Scrapoxy | In Rota |
|---|---|
| A single proxy endpoint for all scrapers | The same, on port `8000` |
| Proxy services | [Integrations](sources-and-pools.md#integrations) for three providers. Others through a **Custom gateway** or a list |
| Lists of HTTP, HTTPS, SOCKS4 and SOCKS5 proxies | [Sources](sources-and-pools.md) that are fetched on a schedule, or a `.txt` import |
| Offline proxies are left out of the pool | Health checks on a schedule, per pool. A request whose connection fails goes to another proxy |
| Automatic rotation | [Random, round robin, least used or time-based](sources-and-pools.md#rotation-strategies) |
| Coverage by country | **Pools → Geo distribution** |
| The same IP for a session | A [session in the username](targeting.md), with providers that support it |

## What Rota does not have

- **Datacenter instances.** Scrapoxy started and stopped machines at AWS, Azure or GCP. Rota only uses proxies that already exist.
- **Auto-scaling.** The number of proxies does not follow your traffic.
- **4G hardware.** There is no integration for proxy farms such as Proxidize. If the device offers an ordinary proxy address, you can add that.
- **Traffic interception.** Rota does not open HTTPS, so it cannot change headers or inject a session cookie for browsers.
- **Ban reports.** A scraper cannot tell Rota that a proxy was banned. It can delete the proxy through the [API](api.md), but a proxy that came from a source returns with the next fetch if it is still on the list.
- **Traffic volume.** Rota counts requests, success and response times, not bytes.

If you depend on one of these, Rota is not a full replacement.

## Moving over

1. Start Rota with the [quick start](../README.md#quick-start), next to Scrapoxy if it is still running. Both may want the same ports: set `PROXY_PORT` and `HTTP_PORT` in `.env` when they do.
2. Under **Sources**, connect your provider or add your list.
3. Under **Pools**, make a pool, turn on its health check and run it once.
4. Under **Users**, add one user per scraper and give it that pool.
5. Point one scraper at `http://user:password@your-host:8000`, compare the results, then move the others.
