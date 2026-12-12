# Adding a proxy provider to Rota

Rota can pull proxies straight from a provider's API. Each provider is a
**source type**: Rota calls it on the source's schedule, then imports the
lines like any other proxy list. That covers dedupe, GeoIP, pool sync and
cleanup.

An integration is **one Go file and one SVG logo**. You don't write any
dashboard code: the dashboard builds the source form from what your provider
declares.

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

## 2. Add the logo

Put it at `core/internal/providers/logos/<id>.svg`. It gets embedded in the
binary and served at `/api/v1/providers/<id>/logo`.

- SVG only
- ≤ 64 KB
- transparent background
- readable on light and dark themes

## 3. Test it

- **Contract test:** `TestProviderContract` (in `contract_test.go`) runs on
  every registered provider. It checks the ID, name, website, field keys and
  types, the select options, that the logo exists, that `Validate("{}")`
  fails, and that secrets get masked. Your provider is covered as soon as it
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
- [ ] `core/internal/providers/logos/<id>.svg`
- [ ] a row in the README **Integrations** table
- [ ] `go vet ./... && go test ./...` green
- [ ] no real credentials anywhere, tests included
