package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Byteful (https://byteful.com) is Rota's sponsor. API reference:
// https://documentation.byteful.com/api-introduction
func init() {
	Register(&byteful{
		baseURL: "https://api.byteful.com/1.0/public/user/",
		client:  &http.Client{Timeout: 30 * time.Second},
		backoff: time.Second,
	})
}

type byteful struct {
	baseURL string
	client  *http.Client
	backoff time.Duration // first 429 retry delay, doubled per attempt
}

type bytefulConfig struct {
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
	// ProxyTypes: any of isp, datacenter, residential, mobile.
	ProxyTypes []string `json:"proxy_types"`
	// Protocol: http (default) or socks5. ISP/datacenter proxies listen on a
	// different port per protocol, so it is sent to the API, and lines come
	// back with a scheme that the source parser keeps.
	Protocol string `json:"protocol,omitempty"`
	// Country (ISO alpha-2) narrows the residential gateway; empty = any.
	Country string `json:"country,omitempty"`
}

const bytefulPerPage = 100

// bytefulMaxPages caps list paging so a misbehaving API can't loop forever.
const bytefulMaxPages = 1000

func (b *byteful) Info() Info {
	return Info{
		ID:          "byteful",
		Name:        "Byteful",
		Description: "Ethical residential, mobile, ISP and datacenter proxies, plus scraping and AI automation tools.",
		Website:     "https://byteful.com/?utm_source=rota&utm_medium=dashboard&utm_campaign=rota_github_sponsorship",
		Promo:       "Use code ROTA10: 10% off residential proxies.",
		Sponsor:     true,
		Fields: []Field{
			{Key: "public_key", Label: "Public API key", Type: FieldSecret, Required: true, Help: "In your Byteful dashboard under Developer → API keys."},
			{Key: "private_key", Label: "Private API key", Type: FieldSecret, Required: true},
			{Key: "proxy_types", Label: "Proxy types", Type: FieldMultiSelect, Required: true, Default: []string{"residential"}, Options: []Option{
				{Value: "isp", Label: "ISP"},
				{Value: "datacenter", Label: "Datacenter"},
				{Value: "residential", Label: "Residential"},
				{Value: "mobile", Label: "Mobile"},
			}},
			{Key: "protocol", Label: "Protocol", Type: FieldSelect, Default: "http", Options: []Option{
				{Value: "http", Label: "HTTP"},
				{Value: "socks5", Label: "SOCKS5"},
			}},
			{Key: "country", Label: "Residential and mobile country", Type: FieldCountry,
				Help: "Two-letter code, e.g. gb. Leave empty for any country. The gateways are hostnames, so GeoIP gives them no country: add them to pools by hand or by tag. Clients can also pick a country per request. One residential and one mobile source per protocol."},
		},
	}
}

func (b *byteful) parse(raw json.RawMessage) (bytefulConfig, error) {
	var c bytefulConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("invalid byteful config: %w", err)
	}
	if c.PublicKey == "" || c.PrivateKey == "" {
		return c, errors.New("byteful: public_key and private_key are required")
	}
	if len(c.ProxyTypes) == 0 {
		return c, errors.New("byteful: choose at least one proxy type")
	}
	for _, t := range c.ProxyTypes {
		if t != "isp" && t != "datacenter" && t != "residential" && t != "mobile" {
			return c, fmt.Errorf("byteful: unknown proxy type %q", t)
		}
	}
	if c.Protocol == "" {
		c.Protocol = "http"
	}
	if c.Protocol != "http" && c.Protocol != "socks5" {
		return c, errors.New("byteful: protocol must be http or socks5")
	}
	if c.Country != "" && len(c.Country) != 2 {
		return c, errors.New("byteful: country must be an ISO alpha-2 code")
	}
	return c, nil
}

// ExclusiveKeys: the residential and mobile gateways are each one host:port
// shared by every account, so each belongs to one source per protocol.
func (b *byteful) ExclusiveKeys(raw json.RawMessage) []string {
	c, err := b.parse(raw)
	if err != nil {
		return nil
	}
	var keys []string
	if slices.Contains(c.ProxyTypes, "residential") {
		keys = append(keys, "residential.byteful.com:8765|"+c.Protocol)
	}
	if slices.Contains(c.ProxyTypes, "mobile") {
		keys = append(keys, "mobile.byteful.com:15678|"+c.Protocol)
	}
	return keys
}

func (b *byteful) Validate(raw json.RawMessage) error {
	_, err := b.parse(raw)
	return err
}

// Fetch lists ISP/datacenter proxies (real IPs, paged) and, for residential,
// one rotating gateway entry: every residential line shares the same
// host:port, and Byteful rotates the exit IP per request on its side.
func (b *byteful) Fetch(ctx context.Context, raw json.RawMessage) ([]string, error) {
	c, err := b.parse(raw)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, t := range c.ProxyTypes {
		if t == "residential" || t == "mobile" {
			// One rotating gateway line; targeting is applied per request.
			q := url.Values{
				"list_count":        {"1"},
				"list_session_type": {"rotating"},
				"list_format":       {c.Protocol},
			}
			if c.Country != "" {
				q.Set("country_id", c.Country)
			}
			got, err := b.get(ctx, c, t+"/list", q)
			if err != nil {
				return nil, fmt.Errorf("byteful %s: %w", t, err)
			}
			lines = append(lines, got...)
			continue
		}
		for page := 1; page <= bytefulMaxPages; page++ {
			q := url.Values{
				"proxy_type":    {t},
				"list_protocol": {c.Protocol},
				"list_format":   {c.Protocol},
				"page":          {strconv.Itoa(page)},
				"per_page":      {strconv.Itoa(bytefulPerPage)},
			}
			got, err := b.get(ctx, c, "proxy/list_by_search", q)
			if err != nil {
				return nil, fmt.Errorf("byteful %s: %w", t, err)
			}
			lines = append(lines, got...)
			if len(got) < bytefulPerPage {
				break
			}
		}
	}
	return lines, nil
}

// get calls a list endpoint and returns its data array.
func (b *byteful) get(ctx context.Context, c bytefulConfig, path string, q url.Values) ([]string, error) {
	raw, err := b.getData(ctx, c, path, q)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("unexpected response: %w", err)
	}
	return out, nil
}

// getData calls an endpoint and returns its raw "data" field. A 429 is
// retried with exponential backoff, as the API docs recommend.
func (b *byteful) getData(ctx context.Context, c bytefulConfig, path string, q url.Values) (json.RawMessage, error) {
	delay := b.backoff
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL+path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-API-Public-Key", c.PublicKey)
		req.Header.Set("X-API-Private-Key", c.PrivateKey)
		req.Header.Set("User-Agent", "Rota")

		resp, err := b.client.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if resp.StatusCode == http.StatusTooManyRequests && attempt < 3 {
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			delay *= 2
			continue
		}

		var out struct {
			Data    json.RawMessage `json:"data"`
			Error   string          `json:"error"`
			Message string          `json:"message"`
		}
		jsonErr := json.Unmarshal(body, &out)
		if resp.StatusCode != http.StatusOK {
			msg := out.Message
			if msg == "" {
				msg = http.StatusText(resp.StatusCode)
			}
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		// A 200 that isn't the documented shape (maintenance page, API
		// change) must fail loudly, not look like an empty account.
		if jsonErr != nil {
			return nil, fmt.Errorf("unexpected response: %w", jsonErr)
		}
		return out.Data, nil
	}
}
