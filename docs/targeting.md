# Residential targeting

Ask for a country, a city or a sticky IP per request.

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

## Custom gateway

Any provider's rotating gateway works without code: add a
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
