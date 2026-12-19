package providers

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// RapidProxy (https://www.rapidproxy.io) is a Rota sponsor. It has no
// documented account API, so a source is one of its rotating gateways with a
// sub-account's credentials. Targeting goes in the username:
// <sub-account>-residential-US-city-NewYork-session-12345678-stime-10.
func init() { Register(&rapidproxy{}) }

type rapidproxy struct{}

type rapidproxyConfig struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Server is the gateway region: us (default), eu or as.
	Server string `json:"server,omitempty"`
	// Protocol: http (default) or socks5; both use the same port.
	Protocol string `json:"protocol,omitempty"`
	// Country (ISO alpha-2) narrows the gateway; empty = any.
	Country string `json:"country,omitempty"`
}

func (r *rapidproxy) Info() Info {
	return Info{
		ID:          "rapidproxy",
		Name:        "RapidProxy",
		Description: "90M+ residential IPs across 195+ countries, with rotating and sticky sessions and non-expiring traffic.",
		Website:     "https://www.rapidproxy.io/?ref=alpkn",
		Promo:       "Use code RAPID10: 10% off.",
		Sponsor:     true,
		Fields: []Field{
			{Key: "username", Label: "Sub-account username", Type: FieldText, Required: true,
				Help: "In your RapidProxy dashboard under Rotating Residential Proxies → Use Proxy → Sub-account list. Not your login email."},
			{Key: "password", Label: "Sub-account password", Type: FieldSecret, Required: true},
			{Key: "server", Label: "Server", Type: FieldSelect, Default: "us", Options: []Option{
				{Value: "us", Label: "Americas"},
				{Value: "eu", Label: "Europe"},
				{Value: "as", Label: "Asia"},
			}, Help: "The entry point closest to Rota. Exits are worldwide on all of them."},
			{Key: "protocol", Label: "Protocol", Type: FieldSelect, Default: "http", Options: []Option{
				{Value: "http", Label: "HTTP"},
				{Value: "socks5", Label: "SOCKS5"},
			}},
			{Key: "country", Label: "Country", Type: FieldCountry,
				Help: "Two-letter code, e.g. gb. Leave empty for any country. The gateway is a hostname, so GeoIP gives it no country: add it to pools by hand or by tag. Clients can also pick a country per request. One source per server and protocol."},
		},
	}
}

func (r *rapidproxy) parse(raw json.RawMessage) (rapidproxyConfig, error) {
	var c rapidproxyConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("invalid rapidproxy config: %w", err)
	}
	if c.Username == "" || c.Password == "" {
		return c, errors.New("rapidproxy: sub-account username and password are required")
	}
	if c.Server == "" {
		c.Server = "us"
	}
	if !slices.Contains([]string{"us", "eu", "as"}, c.Server) {
		return c, errors.New("rapidproxy: server must be us, eu or as")
	}
	if c.Protocol == "" {
		c.Protocol = "http"
	}
	if c.Protocol != "http" && c.Protocol != "socks5" {
		return c, errors.New("rapidproxy: protocol must be http or socks5")
	}
	if c.Country != "" && !ValidCountry(c.Country) {
		return c, errors.New("rapidproxy: country must be a lowercase ISO alpha-2 code")
	}
	return c, nil
}

func (r *rapidproxy) Validate(raw json.RawMessage) error {
	_, err := r.parse(raw)
	return err
}

func (c rapidproxyConfig) upstream() Upstream {
	region := "global"
	if c.Country != "" {
		region = strings.ToUpper(c.Country)
	}
	return Upstream{
		Address:  c.Server + ".rapidproxy.io:5001",
		Username: c.Username + "-residential-" + region,
		Password: c.Password,
	}
}

// Fetch returns the gateway as the source's only proxy line; RapidProxy picks
// the exit IP per request.
func (r *rapidproxy) Fetch(_ context.Context, raw json.RawMessage) ([]string, error) {
	c, err := r.parse(raw)
	if err != nil {
		return nil, err
	}
	u := c.upstream()
	line := url.URL{Scheme: c.Protocol, Host: u.Address, User: url.UserPassword(u.Username, u.Password)}
	return []string{line.String()}, nil
}

// ExclusiveKeys: the gateway is one host:port shared by every account.
func (r *rapidproxy) ExclusiveKeys(raw json.RawMessage) []string {
	c, err := r.parse(raw)
	if err != nil {
		return nil
	}
	return []string{c.upstream().Address + "|" + c.Protocol}
}

// PreviewUpstream implements Previewer.
func (r *rapidproxy) PreviewUpstream(raw json.RawMessage) (Upstream, error) {
	c, err := r.parse(raw)
	if err != nil {
		return Upstream{}, err
	}
	return c.upstream(), nil
}

// Targeting implements Targeter.
func (r *rapidproxy) Targeting(json.RawMessage) (*Targeting, error) {
	// Sticky sessions last 1 to 180 minutes.
	return &Targeting{Keys: TargetKeys, MaxTTL: 3 * time.Hour, Apply: rapidproxyApply}, nil
}

var rapidproxySession = regexp.MustCompile(`^[1-9][0-9]{7}$`)

// rapidproxySessionID maps a Rota session id onto the 8 digits RapidProxy
// uses; other ids are hashed so the same id keeps the same IP.
func rapidproxySessionID(s string) string {
	if rapidproxySession.MatchString(s) {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return strconv.FormatUint(10_000_000+binary.BigEndian.Uint64(sum[:])%90_000_000, 10)
}

// rapidproxyCity writes new_york the way RapidProxy lists it: NewYork.
func rapidproxyCity(s string) string {
	var b strings.Builder
	for w := range strings.SplitSeq(s, "_") {
		if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}

func rapidproxyApply(u Upstream, t Target) (Upstream, error) {
	if t.IsZero() {
		return u, nil
	}
	const product = "-residential-"
	account, region := u.Username, "global"
	if i := strings.LastIndex(account, product); i >= 0 {
		account, region = account[:i], account[i+len(product):]
	}
	if t.Country != "" {
		region = strings.ToUpper(t.Country)
	}
	name := account + product + region
	if t.City != "" {
		name += "-city-" + rapidproxyCity(t.City)
	}
	if t.Session != "" {
		minutes := 10 // RapidProxy's own default
		if t.TTL > 0 {
			minutes = int((t.TTL + time.Minute - 1) / time.Minute)
		}
		name += "-session-" + rapidproxySessionID(t.Session) + "-stime-" + strconv.Itoa(minutes)
	}
	u.Username = name
	return u, nil
}
