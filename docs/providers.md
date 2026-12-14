# Adding a proxy provider to Rota

Rota can pull proxies straight from a provider's API. Each provider is a
**source type**: Rota calls it on the source's schedule, then imports the
lines like any other proxy list. That covers dedupe, GeoIP, pool sync and
cleanup.

An integration is **one Go file** (plus an SVG logo for sponsors). You don't
write any dashboard code: the dashboard builds the source form, the
Integrations page and the balance column from what your provider declares.

### Go integration or Custom gateway?

A rotating residential gateway that takes its targeting in the username,
password or host already works with no code: users add it as a **Custom
gateway** source and describe the syntax with templates, for example

```text
{username}[-country-{country}][-session-{session}][-sesstime-{ttl_minutes}]
```

Write a Go integration when you want more than that: importing proxy lists
from your API, showing the account balance in Rota, or a source form where the
user picks products instead of writing templates.

## 1. Implement `Provider`

Create `core/internal/providers/<id>.go`:

```go
func init() { Register(&acme{client: &http.Client{Timeout: 30 * time.Second}}) }

type acme struct{ client *http.Client }

func (a *acme) Info() Info {
    return Info{
        ID:          "acme",                  // lowercase, stable: stored in proxy_sources.provider
        Name:        "Acme Proxies",
        Description: "One sentence on what you offer.",
        Website:     "https://acme.example/?utm_source=rota", // signup link
        Promo:       "",                      // optional, e.g. a discount code
        Fields: []Field{
            {Key: "api_key", Label: "API key", Type: FieldSecret, Required: true},
            {Key: "type", Label: "Proxy type", Type: FieldSelect, Default: "dc",
                Options: []Option{{Value: "dc", Label: "Datacenter"}, {Value: "res", Label: "Residential"}}},
        },
    }
}

func (a *acme) Validate(cfg json.RawMessage) error { /* parse cfg, return a clear error */ }

func (a *acme) Fetch(ctx context.Context, cfg json.RawMessage) ([]string, error) {
    // Call your API and return lines: host:port, host:port:user:pass,
    // user:pass@host:port or scheme://user:pass@host:port.
}
```

`Sponsor: true` is reserved for project sponsors. It lists the provider first
and adds a badge. See [GitHub Sponsors](https://github.com/sponsors/alpkeskin).

### Field types

| Type | Dashboard control | JSON value |
|---|---|---|
| `text` | text input | string |
| `secret` | password input | string. Masked as `********` in API responses. Left empty on edit, the stored value is kept. |
| `select` | dropdown (`Options` required) | string |
| `multiselect` | checkbox group (`Options` required) | array of strings |
| `country` | 2-letter input | lowercase ISO 3166-1 alpha-2 string |
| `number` | number input | number |
| `bool` | switch | boolean |

`Validate` is the authority: the form only helps. Validate every field your
`Fetch` relies on, and reject an empty config.

### Optional: one source per gateway

Proxies are unique per address and protocol, so two sources that import the
same gateway would overwrite each other's credentials on every fetch. If your
sources import fixed endpoints (a rotating gateway, for example), implement
`Exclusive` and return each one as `host:port|protocol`, lower case:

```go
func (a *acme) ExclusiveKeys(cfg json.RawMessage) []string {
	return []string{"gw.acme.example:7000|" + protocol}
}
```

Rota refuses a source whose keys any other provider source already holds,
whatever its provider.

### Optional capabilities

Each one is an interface; implement it and Rota picks it up. The dashboard
shows a capability only when your provider has it (`capabilities` in
`GET /api/v1/providers` is computed from these interfaces).

**`Targeter`: residential targeting.** Clients ask for a target in Rota's own
syntax (`alice-country-us-session-abc123-ttl-30m`). You say which of Rota's
keys a source supports and how to write a target into the upstream
credentials:

```go
func (a *acme) Targeting(cfg json.RawMessage) (*Targeting, error) {
	return &Targeting{
		Keys:   []string{KeyCountry, KeySession, KeyTTL}, // from TargetKeys
		MaxTTL: 30 * time.Minute,
		// Only the rotating gateway can be targeted, not static ISP lines.
		Targetable: func(u Upstream) bool { return strings.HasPrefix(u.Address, "gw.acme.example:") },
		Apply: func(u Upstream, t Target) (Upstream, error) {
			if t.Country != "" {
				u.Username += "-cc-" + t.Country
			}
			// ...session and ttl the same way
			return u, nil
		},
	}, nil
}
```

`Apply` must not change anything for a zero `Target`, and must give the same
result for the same input (the contract test checks both). Rota only sends a
request to a proxy whose rules support every key the client asked for; with
none, the client gets a 502 naming the key. `byteful_target.go` is the
reference: it rewrites `user_c_us_s_abc_ttl_30m`-style usernames, parsing the
stored one from the right so extra segments survive.

**`Balancer`: account balance.** Return what the account has left as meters:

```go
func (a *acme) Balance(ctx context.Context, cfg json.RawMessage) ([]Meter, error) {
	credit := int64(1245) // minor units
	return []Meter{{Key: "credit", Label: "Credit", Kind: MeterMoney, Value: &credit, Currency: "USD"}}, nil
}
```

Kinds are `money` (minor units), `bytes`, `count` and `date` (plan expiry).
Keys must stay stable: users attach low-balance alerts to them. Leave
`Currency` empty unless your API states it. Rota reads balances every 15
minutes, one source at a time; a failed read keeps the last good balance.
`byteful_balance.go` is the reference.

**`Previewer`.** Only for providers whose upstream comes from the config
itself (the Custom gateway): it lets the source form preview a target before
saving. List-based providers don't need it.

## 2. Add the logo (sponsors)

Sponsors need a logo; for everyone else it's optional. Put it at
`core/internal/providers/logos/<id>.svg`. It gets embedded in the binary and
served at `/api/v1/providers/<id>/logo`.

- SVG only
- ≤ 64 KB
- transparent background
- readable on light and dark themes

## 3. Test it

- **Contract test:** `TestProviderContract` (in `contract_test.go`) runs on
  every registered provider. It checks the ID, name, website, field keys and
  types, the select options, that a sponsor has a logo, that
  `Validate("{}")` fails, that secrets get masked, and for a `Targeter` that
  its keys are Rota's and `Apply` leaves a zero target alone. Your provider is covered as soon as it
  registers.
- **Your own test:** add `<id>_test.go` that serves canned API responses from
  `httptest.NewServer` and checks `Fetch`. Cover paging, auth headers, error
  statuses, and a malformed 200 response. `byteful_test.go` is the reference.

Run:

```bash
cd core && go test ./internal/providers/
```

## 4. Open the PR

Checklist:

- [ ] `core/internal/providers/<id>.go` + `<id>_test.go`
- [ ] `core/internal/providers/logos/<id>.svg` (sponsors)
- [ ] an `exampleConfig` entry in `contract_test.go` if your provider is a `Targeter`
- [ ] a row in the README **Integrations** table
- [ ] `go vet ./... && go test ./...` green
- [ ] no real credentials anywhere, tests included
