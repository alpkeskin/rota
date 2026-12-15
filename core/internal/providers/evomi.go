package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Evomi (https://evomi.com) is a Rota sponsor. API reference:
// https://docs.evomi.com/public-api/endpoints/
func init() {
	Register(&evomi{
		baseURL: "https://api.evomi.com/public",
		client:  &http.Client{Timeout: 30 * time.Second},
	})
}

type evomi struct {
	baseURL string
	client  *http.Client
}

type evomiConfig struct {
	APIKey string `json:"api_key"`
	// ProxyTypes: any of the evomiProducts keys.
	ProxyTypes []string `json:"proxy_types"`
	// Protocol: http (default) or socks5; each has its own gateway port.
	Protocol string `json:"protocol,omitempty"`
	// Country (ISO alpha-2) narrows the rotating gateways; empty = any.
	Country string `json:"country,omitempty"`
}

// evomiGateway is one rotating product: its code in GET /public and its
// fixed endpoint, used to claim the gateway and recognise it for targeting.
type evomiGateway struct {
	code, label, host string
	http, socks5      int
}

var evomiProducts = map[string]evomiGateway{
	"residential":      {"rp", "Premium residential", "premium-residential.evomi.com", 1000, 1002},
	"core_residential": {"rpc", "Core residential", "core-residential.evomi.com", 1000, 1002},
	"mobile":           {"mp", "Mobile", "mp.evomi.com", 3000, 3002},
	"datacenter":       {"dcp", "Datacenter", "dcp.evomi.com", 2000, 2002},
}

const evomiStatic = "static_residential"

func (e *evomi) Info() Info {
	return Info{
		ID:          "evomi",
		Name:        "Evomi",
		Description: "Swiss-quality residential, mobile, datacenter and static residential proxies, plus scraping APIs.",
		Website:     "https://evomi.com/?utm_source=rota&utm_medium=dashboard&utm_campaign=rota_github_sponsorship",
		Promo:       "Use code ROTA5: 5% off.",
		Sponsor:     true,
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: FieldSecret, Required: true, Help: "In your Evomi dashboard under Settings → API."},
			{Key: "proxy_types", Label: "Proxy types", Type: FieldMultiSelect, Required: true, Default: []string{"residential"}, Options: []Option{
				{Value: "residential", Label: "Premium residential"},
				{Value: "core_residential", Label: "Core residential"},
				{Value: "mobile", Label: "Mobile"},
				{Value: "datacenter", Label: "Datacenter"},
				{Value: evomiStatic, Label: "Static residential (ISP)"},
			}},
			{Key: "protocol", Label: "Protocol", Type: FieldSelect, Default: "http", Options: []Option{
				{Value: "http", Label: "HTTP"},
				{Value: "socks5", Label: "SOCKS5"},
			}},
			{Key: "country", Label: "Rotating gateway country", Type: FieldCountry,
				Help: "Two-letter code, e.g. gb. Leave empty for any country. The gateways are hostnames, so GeoIP gives them no country: add them to pools by hand or by tag. Clients can also pick a country per request. One source per gateway and protocol."},
		},
	}
}

func (e *evomi) parse(raw json.RawMessage) (evomiConfig, error) {
	var c evomiConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("invalid evomi config: %w", err)
	}
	if c.APIKey == "" {
		return c, errors.New("evomi: api_key is required")
	}
	if len(c.ProxyTypes) == 0 {
		return c, errors.New("evomi: choose at least one proxy type")
	}
	for _, t := range c.ProxyTypes {
		if _, ok := evomiProducts[t]; !ok && t != evomiStatic {
			return c, fmt.Errorf("evomi: unknown proxy type %q", t)
		}
	}
	if c.Protocol == "" {
		c.Protocol = "http"
	}
	if c.Protocol != "http" && c.Protocol != "socks5" {
		return c, errors.New("evomi: protocol must be http or socks5")
	}
	if c.Country != "" && !ValidCountry(c.Country) {
		return c, errors.New("evomi: country must be a lowercase ISO alpha-2 code")
	}
	return c, nil
}

func (e *evomi) Validate(raw json.RawMessage) error {
	_, err := e.parse(raw)
	return err
}

func (g evomiGateway) port(protocol string) int {
	if protocol == "socks5" {
		return g.socks5
	}
	return g.http
}

// ExclusiveKeys: each rotating gateway is one host:port shared by every
// account, so it belongs to one source per protocol.
func (e *evomi) ExclusiveKeys(raw json.RawMessage) []string {
	c, err := e.parse(raw)
	if err != nil {
		return nil
	}
	var keys []string
	for _, t := range c.ProxyTypes {
		if g, ok := evomiProducts[t]; ok {
			keys = append(keys, g.host+":"+strconv.Itoa(g.port(c.Protocol))+"|"+c.Protocol)
		}
	}
	return keys
}

// evomiAccount is GET /public: credentials and balance per product.
type evomiAccount struct {
	Products map[string]json.RawMessage `json:"products"`
}

type evomiProduct struct {
	Username  string  `json:"username"`
	Password  string  `json:"password"`
	BalanceMB float64 `json:"balance_mb"`
	Endpoint  string  `json:"endpoint"`
	Ports     struct {
		HTTP   int `json:"http"`
		SOCKS5 int `json:"socks5"`
	} `json:"ports"`
}

type evomiStaticProduct struct {
	Packages []struct {
		Username   string `json:"username"`
		ExpiryDate string `json:"expiryDate"`
		IPs        []struct {
			Password string `json:"password"`
			IPInfo   struct {
				IP       string `json:"ip"`
				OnServer int    `json:"onServer"`
			} `json:"ipInfo"`
		} `json:"ips"`
	} `json:"packages"`
	Servers map[string]struct {
		Hostname string `json:"hostname"`
	} `json:"staticServerEndpoints"`
	Ports struct {
		HTTP   int `json:"http"`
		SOCKS5 int `json:"socks5"`
	} `json:"ports"`
}

// product decodes products[code]; ok is false when the account lacks it.
func (a *evomiAccount) product(code string, v any) (bool, error) {
	raw, ok := a.Products[code]
	if !ok || string(raw) == "null" {
		return false, nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, fmt.Errorf("unexpected %s product: %w", code, err)
	}
	return true, nil
}

// Fetch returns one gateway line per rotating product (Evomi picks the exit
// IP per request) and one line per rented static residential IP.
func (e *evomi) Fetch(ctx context.Context, raw json.RawMessage) ([]string, error) {
	c, err := e.parse(raw)
	if err != nil {
		return nil, err
	}
	acct, err := e.account(ctx, c)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, t := range c.ProxyTypes {
		if t == evomiStatic {
			got, err := evomiStaticLines(acct, c.Protocol)
			if err != nil {
				return nil, err
			}
			lines = append(lines, got...)
			continue
		}
		g := evomiProducts[t]
		var p evomiProduct
		ok, err := acct.product(g.code, &p)
		if err != nil {
			return nil, fmt.Errorf("evomi: %w", err)
		}
		if !ok || p.Username == "" || p.Endpoint == "" {
			return nil, fmt.Errorf("evomi: this account has no %s product", g.label)
		}
		port := p.Ports.HTTP
		if c.Protocol == "socks5" {
			port = p.Ports.SOCKS5
		}
		password := p.Password
		if c.Country != "" {
			password += "_country-" + c.Country
		}
		lines = append(lines, fmt.Sprintf("%s://%s:%s@%s:%d", c.Protocol, p.Username, password, p.Endpoint, port))
	}
	return lines, nil
}

// evomiStaticLines lists rented static IPs. The IP is chosen by prefixing
// the password with it, on the gateway server the IP lives on.
func evomiStaticLines(acct *evomiAccount, protocol string) ([]string, error) {
	var s evomiStaticProduct
	if _, err := acct.product("static_residential", &s); err != nil {
		return nil, fmt.Errorf("evomi: %w", err)
	}
	port := s.Ports.HTTP
	if protocol == "socks5" {
		port = s.Ports.SOCKS5
	}
	var lines []string
	for _, pkg := range s.Packages {
		for _, ip := range pkg.IPs {
			srv, ok := s.Servers[strconv.Itoa(ip.IPInfo.OnServer)]
			if !ok || srv.Hostname == "" || ip.IPInfo.IP == "" {
				return nil, fmt.Errorf("evomi: static IP %q has no gateway server", ip.IPInfo.IP)
			}
			lines = append(lines, fmt.Sprintf("%s://%s:%s_%s@%s:%d", protocol, pkg.Username, ip.IPInfo.IP, ip.Password, srv.Hostname, port))
		}
	}
	return lines, nil
}

// account calls GET /public.
func (e *evomi) account(ctx context.Context, c evomiConfig) (*evomiAccount, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-apikey", c.APIKey)
	req.Header.Set("User-Agent", "Rota")
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("evomi: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("evomi: %w", err)
	}
	var out struct {
		Success bool `json:"success"`
		evomiAccount
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	jsonErr := json.Unmarshal(body, &out)
	if resp.StatusCode != http.StatusOK {
		msg := out.Error
		if msg == "" {
			msg = out.Message
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("evomi: HTTP %d: %s", resp.StatusCode, msg)
	}
	// A 200 that isn't the documented shape must not look like an empty account.
	if jsonErr != nil || !out.Success || out.Products == nil {
		return nil, fmt.Errorf("evomi: unexpected response: %.200s", body)
	}
	return &out.evomiAccount, nil
}

// Balance reports traffic left on each rotating product this source uses
// and the earliest static residential package expiry.
func (e *evomi) Balance(ctx context.Context, raw json.RawMessage) ([]Meter, error) {
	c, err := e.parse(raw)
	if err != nil {
		return nil, err
	}
	acct, err := e.account(ctx, c)
	if err != nil {
		return nil, err
	}
	var meters []Meter
	for _, t := range c.ProxyTypes {
		if t == evomiStatic {
			var s evomiStaticProduct
			if _, err := acct.product("static_residential", &s); err != nil {
				return nil, fmt.Errorf("evomi: %w", err)
			}
			var earliest *time.Time
			for _, p := range s.Packages {
				when, err := time.Parse(time.RFC3339, p.ExpiryDate)
				if err != nil {
					continue // packages without an expiry don't run out
				}
				if earliest == nil || when.Before(*earliest) {
					earliest = &when
				}
			}
			if earliest != nil {
				meters = append(meters, Meter{Key: "static_expiry", Label: "Static residential plan", Kind: MeterDate, Date: earliest})
			}
			continue
		}
		g := evomiProducts[t]
		var p evomiProduct
		ok, err := acct.product(g.code, &p)
		if err != nil {
			return nil, fmt.Errorf("evomi: %w", err)
		}
		if !ok {
			continue
		}
		// balance_mb is decimal megabytes.
		left := int64(p.BalanceMB * 1e6)
		meters = append(meters, Meter{Key: g.code + "_bytes", Label: g.label + " traffic", Kind: MeterBytes, Value: &left})
	}
	return meters, nil
}
