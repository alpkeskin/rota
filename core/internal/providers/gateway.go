package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func init() { Register(&gateway{}) }

// gateway is the Custom gateway: one rotating gateway of any provider,
// targeted by filling templates, with no Go code per provider.
type gateway struct{}

type gatewayConfig struct {
	Address          string `json:"address"`
	Protocol         string `json:"protocol"`
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	UsernameTemplate string `json:"username_template,omitempty"`
	PasswordTemplate string `json:"password_template,omitempty"`
	AddressTemplate  string `json:"address_template,omitempty"`
	MaxTTLMinutes    *int   `json:"max_ttl_minutes,omitempty"`
}

// gatewayParsed is a validated config with its templates parsed (nil when
// the template is empty: that part keeps its stored value).
type gatewayParsed struct {
	gatewayConfig
	user, pass, addr *tmpl
	maxTTL           time.Duration
}

// gatewayProtocols leaves out socks4: it has no password and the dialer
// never sends its user id, so a socks4 gateway can't be targeted.
var gatewayProtocols = []string{"http", "socks5"}

func (g *gateway) Info() Info {
	tplHelp := "Placeholders: {username} {password} {country} {COUNTRY} {city} {session} {ttl_minutes} {ttl_seconds}. Put target placeholders inside [ ], which is left out when the request doesn't set them."
	return Info{
		ID:          "gateway",
		Name:        "Custom gateway",
		Description: "Any provider's residential gateway, targeted with templates.",
		Website:     "https://github.com/alpkeskin/rota#residential-targeting",
		Fields: []Field{
			{Key: "address", Label: "Gateway address", Type: FieldText, Required: true, Help: "host:port, e.g. gate.example.com:7000"},
			{Key: "protocol", Label: "Protocol", Type: FieldSelect, Required: true, Default: "http", Options: []Option{
				{Value: "http", Label: "HTTP"}, {Value: "socks5", Label: "SOCKS5"},
			}},
			{Key: "username", Label: "Username", Type: FieldText},
			{Key: "password", Label: "Password", Type: FieldSecret},
			{Key: "username_template", Label: "Username template", Type: FieldText,
				Help: "e.g. {username}[-country-{country}][-session-{session}]. " + tplHelp},
			{Key: "password_template", Label: "Password template", Type: FieldText,
				Help: "For providers that read targeting from the password, e.g. {password}[_country-{country}]. Leave empty to send the password as is."},
			{Key: "address_template", Label: "Address template", Type: FieldText,
				Help: "For providers that pick the country by host, e.g. [{country}.]gate.example.com:7000. Leave empty to use the gateway address."},
			{Key: "max_ttl_minutes", Label: "Longest session (minutes)", Type: FieldNumber, Default: 1440,
				Help: "The longest sticky session the provider allows. 0 if it takes no session time."},
		},
	}
}

func (g *gateway) parse(raw json.RawMessage) (*gatewayParsed, error) {
	var p gatewayParsed
	if err := json.Unmarshal(raw, &p.gatewayConfig); err != nil {
		return nil, fmt.Errorf("invalid gateway config: %w", err)
	}
	if !validHostPort(p.Address) {
		return nil, errors.New("gateway: address must be host:port")
	}
	if !slices.Contains(gatewayProtocols, p.Protocol) {
		return nil, errors.New("gateway: protocol must be http or socks5")
	}
	p.maxTTL = 1440 * time.Minute
	if p.MaxTTLMinutes != nil {
		if *p.MaxTTLMinutes < 0 {
			return nil, errors.New("gateway: longest session can't be negative")
		}
		p.maxTTL = time.Duration(*p.MaxTTLMinutes) * time.Minute
	}
	for _, f := range []struct {
		src string
		dst **tmpl
	}{{p.UsernameTemplate, &p.user}, {p.PasswordTemplate, &p.pass}, {p.AddressTemplate, &p.addr}} {
		if f.src == "" {
			continue
		}
		t, err := parseTemplate(f.src)
		if err != nil {
			return nil, fmt.Errorf("gateway: %w", err)
		}
		for _, ph := range t.Required() {
			if placeholderKey(ph) != "" {
				return nil, fmt.Errorf("gateway: put {%s} inside [ ] so requests without it still work", ph)
			}
		}
		*f.dst = t
	}
	if p.addr != nil {
		for _, v := range []map[string]string{{}, gatewaySample} {
			if out := p.addr.Render(v); !validHostPort(out) {
				return nil, fmt.Errorf("gateway: address template renders %q, not host:port", out)
			}
		}
	}
	return &p, nil
}

// gatewaySample is a full target used to check templates.
var gatewaySample = map[string]string{"country": "us", "COUNTRY": "US", "city": "new_york", "session": "abc123", "ttl_minutes": "30", "ttl_seconds": "1800"}

func validHostPort(s string) bool {
	host, port, err := net.SplitHostPort(s)
	n, perr := strconv.Atoi(port)
	return err == nil && host != "" && perr == nil && n > 0 && n < 65536
}

func (g *gateway) Validate(raw json.RawMessage) error {
	_, err := g.parse(raw)
	return err
}

// Fetch returns the gateway itself as the source's only proxy line.
func (g *gateway) Fetch(_ context.Context, raw json.RawMessage) ([]string, error) {
	p, err := g.parse(raw)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: p.Protocol, Host: p.Address}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return []string{u.String()}, nil
}

func (g *gateway) ExclusiveKeys(raw json.RawMessage) []string {
	p, err := g.parse(raw)
	if err != nil {
		return nil
	}
	return []string{strings.ToLower(p.Address) + "|" + p.Protocol}
}

func (g *gateway) PreviewUpstream(raw json.RawMessage) (Upstream, error) {
	p, err := g.parse(raw)
	if err != nil {
		return Upstream{}, err
	}
	return Upstream{Address: p.Address, Username: p.Username, Password: p.Password}, nil
}

// Targeting returns nil when no template uses a target placeholder.
func (g *gateway) Targeting(raw json.RawMessage) (*Targeting, error) {
	p, err := g.parse(raw)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, t := range []*tmpl{p.user, p.pass, p.addr} {
		if t == nil {
			continue
		}
		for _, ph := range t.Placeholders() {
			if k := placeholderKey(ph); k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	slices.SortFunc(keys, func(a, b string) int { return slices.Index(TargetKeys, a) - slices.Index(TargetKeys, b) })
	return &Targeting{
		Keys:   keys,
		MaxTTL: p.maxTTL,
		Apply: func(u Upstream, t Target) (Upstream, error) {
			if t.IsZero() {
				return u, nil
			}
			v := map[string]string{
				"username": u.Username, "password": u.Password,
				"country": t.Country, "COUNTRY": strings.ToUpper(t.Country),
				"city": t.City, "session": t.Session,
			}
			if t.TTL > 0 {
				v["ttl_minutes"] = strconv.Itoa(int((t.TTL + time.Minute - 1) / time.Minute))
				v["ttl_seconds"] = strconv.Itoa(int((t.TTL + time.Second - 1) / time.Second))
			}
			out := u
			if p.user != nil {
				out.Username = p.user.Render(v)
			}
			if p.pass != nil {
				out.Password = p.pass.Render(v)
			}
			if p.addr != nil {
				out.Address = p.addr.Render(v)
			}
			return out, nil
		},
	}, nil
}
