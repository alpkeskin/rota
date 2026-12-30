# Sources, pools and users

How proxies get into Rota, how they are grouped, and who may use them.

## How Proxy Sources work

1. Go to **Sources** in the dashboard
2. Add a URL pointing to a plain-text proxy list (one `ip:port` per line)
3. Choose the protocol and refresh interval
4. Pick **Fetch now** from the row menu or wait for the scheduler

The system will:
- Download and parse the list
- Upsert proxies into the database (duplicates ignored)
- Automatically look up GeoIP data for every new proxy
- Re-sync all pools that have `Auto-sync` enabled

## Integrations

Rota can import proxies straight from a provider's account, with no list URL
needed. In **Sources**, click **Add source** and pick the provider as **Type**:
the form shows that provider's fields. API keys are write-only. The API returns
them masked, and leaving them empty on edit keeps the stored ones.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../static/integrations-dark.png">
  <img src="../static/integrations.png" alt="Add source dialog with Byteful selected: sponsor note, API key fields, proxy types and protocol" width="720">
</picture>

| Provider | Proxy types | Notes |
|---|---|---|
| [Byteful](https://byteful.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship) 💎 | ISP, datacenter, residential, mobile | Targeting and balance. See below. Code ROTA10: 10% off residential |
| [Evomi](https://evomi.com/?utm_source=github&utm_medium=github-sponsor&utm_campaign=rota_github_sponsorship) 💎 | Residential (premium, core), mobile, datacenter, static residential | Targeting and balance. See below. Code ROTA5: 5% off |
| [RapidProxy](https://www.rapidproxy.io/?ref=alpkn) 💎 | Rotating residential | Targeting. See below. Code RAPID10: 10% off |
| Custom gateway | Any provider's residential gateway | Targeting through templates, no code. See [Residential targeting](targeting.md) |

**Byteful**

- Keys: create an API key pair under **Developer → API keys**.
- **ISP / Datacenter:** every proxy on your account is imported with its own
  IP.
- **Residential / Mobile:** one rotating gateway entry each, on
  `residential.byteful.com` and `mobile.byteful.com` (host and port come from
  the API). Byteful picks a new exit IP per request, optionally limited to one
  country. Clients can ask for a country, city or sticky session per request
  (see [Residential targeting](targeting.md)). The gateways are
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
  [Residential targeting](targeting.md)); session ids outside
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
  request (see [Residential targeting](targeting.md)). RapidProxy may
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
and a webhook, the same as pool alerts: generic JSON, or Telegram's
`sendMessage` URL for a generated text. A failed balance check never fires an
alert.

Every provider is listed on the **Integrations** page, with what it supports
and how many sources use it. **Connect** opens **Add source** with the
provider chosen.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../static/integrations-page-dark.png">
  <img src="../static/integrations-page.png" alt="Integrations page: Byteful (sponsor, targeting and balance, connected to one source) and Custom gateway (targeting), each with a Connect button" width="720">
</picture>

**Are you a proxy provider?** An integration is one Go file (plus an SVG logo
for sponsors), with no dashboard code. See [docs/providers.md](providers.md) and open a
PR.

## Geo Distribution & Pools

After proxies are geolocated, open the **Pools → Geo distribution** tab:

- Browse all proxy-holding countries; click a country to expand cities
- Check individual countries or cities; mix them freely
- Click **Create Pool from selection** — the pool is created and filled instantly

Pools also support **ISP filters** (substring match, OR logic) and **tag filters** (AND logic — proxy must carry all specified tags). Combine geo + ISP + tags in any combination.

### Pool Sync Modes

| Mode | Behaviour |
|------|-----------|
| `auto` | Pool membership is rebuilt automatically after every proxy import or geo-enrichment |
| `manual` | Membership only changes when you press **Sync** — useful for curated pools |

### Exporting a Pool

```bash
# Plain text — one protocol://ip:port per line
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost/api/v1/pools/{id}/export?format=txt" -o pool.txt

# CSV — with status, geo, ISP, success rate
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost/api/v1/pools/{id}/export?format=csv" -o pool.csv
```

## Per-User Routing

1. Create pools for each location/use-case
2. Go to **Users**, click **Add user**
3. Set a main pool and optional fallback pools (in priority order)
4. Configure max retries across the chain and an optional `requests_per_minute` cap: past it, the proxy answers `429` with `Retry-After` until the last minute has room again (targets of one user share the cap)

Users connect as:
```
http://username:password@your-proxy-host:8000
```

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../static/routing-dark.png">
  <img src="../static/routing.png" alt="Flowchart: request on :8000 → with credentials use the user's main pool, fall back to the next pool when none is alive, forward via a proxy, retry with a fresh proxy until it answers; without credentials use global rotation" width="640">
</picture>

If the main pool has no live IPs the request automatically cascades to the next fallback pool; each retry skips the proxies that already failed. Sticky pools with a high count are an [exception](#rotation-strategies).

### Exporting a user's working proxies

Turn on **Export API** for the user, then fetch the alive proxies of their main pool (or one of their fallback pools) with the user's own credentials — handy for tools that want a raw list instead of routing through Rota:

```bash
# One proxy per line; default = the user's main pool, raw address[:user:pass]
curl "http://localhost/api/v1/proxy-users/export-working-proxies?username=myuser&password=mypassword"

# A specific pool, capped, as protocol://[user:pass@]address
curl "http://localhost/api/v1/proxy-users/export-working-proxies?username=myuser&password=mypassword&pool=US%20Residential&count=50&format=url"
```

Asking for a pool that is not assigned to the user returns `403`. The dashboard builds this link for you from the row menu (**Users → ⌄ → Export link**). The password travels in the query string, so keep such links private.

## Rotation Strategies

For requests without a proxy user, chosen under **Settings**:

- **Random**: Select a random proxy for each request
- **Round Robin**: Distribute requests evenly across all proxies
- **Least Connections**: Route to the proxy that has been used least so far
- **Time-Based**: Rotate proxies at fixed intervals. Every request in an interval gets the same proxy, so when that proxy fails, no other one is tried until the interval ends

For requests that go through a pool, chosen per pool:

- **Round robin**: Each request takes the next proxy
- **Random**: Select a random proxy for each request
- **Sticky**: Stay on one proxy for N requests, then move to the next. After a failure Rota looks at the next 10 picks for another proxy. With N well above 10 those can all be the failed one, and the request then moves on to the fallback pool or fails
