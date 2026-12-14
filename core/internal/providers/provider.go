// Package providers holds integrations with commercial proxy providers.
//
// A provider is a kind of proxy source: instead of downloading a plain-text
// list from a URL, the source service asks the provider for proxy lines and
// runs them through the same import pipeline (upsert, geo, pool sync,
// cleanup). Adding a provider means one file that implements Provider and
// calls Register from init(), plus logos/<id>.svg. The dashboard builds the
// source form from Info, so no frontend code is needed. See docs/providers.md.
package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"
)

// FieldType tells the dashboard which control to render for a config field.
type FieldType string

const (
	FieldText        FieldType = "text"
	FieldSecret      FieldType = "secret" // write-only: masked in responses, kept when left empty
	FieldSelect      FieldType = "select"
	FieldMultiSelect FieldType = "multiselect" // value is a JSON array of option values
	FieldCountry     FieldType = "country"     // ISO 3166-1 alpha-2, lowercase
	FieldNumber      FieldType = "number"
	FieldBool        FieldType = "bool"
)

// Option is one choice of a select or multiselect field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Field describes one top-level key of a provider's config. It drives the
// dashboard form only; Validate stays the authority on what is accepted.
type Field struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	Type     FieldType `json:"type"`
	Required bool      `json:"required"`
	Options  []Option  `json:"options,omitempty"`
	Default  any       `json:"default,omitempty"`
	Help     string    `json:"help,omitempty"`
}

// Info is what the dashboard shows about a provider.
type Info struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Website     string  `json:"website"`         // signup link; UTM parameters allowed
	Promo       string  `json:"promo,omitempty"` // e.g. a discount code
	Sponsor     bool    `json:"sponsor"`         // sponsors are listed first and badged
	Fields      []Field `json:"fields"`
	// Capabilities is computed by InfoOf from the optional interfaces the
	// provider implements; never set it by hand.
	Capabilities []string `json:"capabilities"`
}

// Provider fetches proxies from a provider's API.
type Provider interface {
	// Info describes the provider and its config fields.
	Info() Info
	// Validate checks a config before it is saved.
	Validate(cfg json.RawMessage) error
	// Fetch returns proxy lines in any form the source parser accepts
	// (host:port, host:port:user:pass, scheme://user:pass@host:port, ...).
	Fetch(ctx context.Context, cfg json.RawMessage) ([]string, error)
}

// Upstream is what the engine dials: one proxy's address and credentials.
type Upstream struct {
	Address  string // host:port
	Username string
	Password string
}

// Targeting is what one source's proxies accept. Built once per source.
type Targeting struct {
	Keys       []string              // subset of TargetKeys
	MaxTTL     time.Duration         // 0 = no ttl support
	Targetable func(u Upstream) bool // nil = every proxy of the source
	// Apply returns the upstream to dial for t. It replaces the parts t sets
	// and keeps the stored value for parts t leaves empty.
	Apply func(u Upstream, t Target) (Upstream, error)
}

// Supports returns the keys of t these rules can't serve: keys not in Keys,
// and ttl when it exceeds MaxTTL.
func (tg *Targeting) Supports(t Target) []string {
	var missing []string
	for _, k := range t.Keys() {
		if !slices.Contains(tg.Keys, k) || (k == KeyTTL && t.TTL > tg.MaxTTL) {
			missing = append(missing, k)
		}
	}
	return missing
}

// Targeter is optional. cfg is the source's provider_config. Return
// (nil, nil) when this source's proxies can't be targeted.
type Targeter interface {
	Targeting(cfg json.RawMessage) (*Targeting, error)
}

// Meter kinds.
const (
	MeterMoney = "money"
	MeterBytes = "bytes"
	MeterCount = "count"
	MeterDate  = "date"
)

// Meter is one balance figure a provider reports.
type Meter struct {
	Key      string     `json:"key"`                // stable within the provider, e.g. "credit"
	Label    string     `json:"label"`              // e.g. "Credit", "Residential traffic"
	Kind     string     `json:"kind"`               // money | bytes | count | date
	Value    *int64     `json:"value,omitempty"`    // money in minor units; bytes; count
	Limit    *int64     `json:"limit,omitempty"`    // same unit, when the plan has a cap
	Currency string     `json:"currency,omitempty"` // ISO 4217 for money; "" = unknown
	Date     *time.Time `json:"date,omitempty"`     // for "date", e.g. plan expiry
}

// Balancer is optional: providers whose account balance can be read.
type Balancer interface {
	Balance(ctx context.Context, cfg json.RawMessage) ([]Meter, error)
}

// Previewer is optional: providers whose upstream can be built from config
// alone, so the dashboard can preview a target before the first fetch.
type Previewer interface {
	PreviewUpstream(cfg json.RawMessage) (Upstream, error)
}

// InfoOf returns p.Info() with Capabilities filled from its interfaces.
func InfoOf(p Provider) Info {
	info := p.Info()
	info.Capabilities = []string{}
	if _, ok := p.(Targeter); ok {
		info.Capabilities = append(info.Capabilities, "targeting")
	}
	if _, ok := p.(Balancer); ok {
		info.Capabilities = append(info.Capabilities, "balance")
	}
	if _, ok := p.(Previewer); ok {
		info.Capabilities = append(info.Capabilities, "preview")
	}
	return info
}

// TargetingFor returns the targeting rules of a source, or (nil, nil) when
// its provider is empty, unknown or not a Targeter.
func TargetingFor(provider string, cfg json.RawMessage) (*Targeting, error) {
	p, ok := registry[provider]
	if !ok {
		return nil, nil
	}
	tp, ok := p.(Targeter)
	if !ok {
		return nil, nil
	}
	return tp.Targeting(cfg)
}

// Exclusive is implemented by providers whose sources import fixed
// endpoints. Proxies are unique per (address, protocol), so two sources
// importing the same gateway would overwrite each other's row on every
// fetch. Each key is "host:port|protocol", lower case; the source API refuses
// a key any other provider source already holds.
type Exclusive interface {
	ExclusiveKeys(cfg json.RawMessage) []string
}

// ExclusiveKeysFor returns the gateway keys a source config claims, or nil.
func ExclusiveKeysFor(provider string, cfg json.RawMessage) []string {
	ex, ok := registry[provider].(Exclusive)
	if !ok {
		return nil
	}
	return ex.ExclusiveKeys(cfg)
}

var registry = map[string]Provider{}

// Register makes a provider available under Info().ID. Call it from init().
func Register(p Provider) {
	id := p.Info().ID
	if id == "" {
		panic("providers: empty id")
	}
	if _, dup := registry[id]; dup {
		panic("providers: duplicate id " + id)
	}
	registry[id] = p
}

// List returns every provider's Info: sponsors first, then by name.
func List() []Info {
	out := make([]Info, 0, len(registry))
	for _, p := range registry {
		out = append(out, InfoOf(p))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sponsor != out[j].Sponsor {
			return out[i].Sponsor
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// secretFields returns the keys of p's secret fields.
func secretFields(p Provider) []string {
	var keys []string
	for _, f := range p.Info().Fields {
		if f.Type == FieldSecret {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

// Get returns the provider registered under id.
func Get(id string) (Provider, error) {
	p, ok := registry[id]
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", id)
	}
	return p, nil
}

// secretMask replaces a stored secret in API responses.
const secretMask = "********"

// Redact returns cfg with every secret field that has a value replaced by a
// mask, so API responses never carry provider credentials.
func Redact(id string, cfg json.RawMessage) json.RawMessage {
	p, err := Get(id)
	if err != nil || len(cfg) == 0 {
		return cfg
	}
	var m map[string]any
	if json.Unmarshal(cfg, &m) != nil {
		return nil
	}
	for _, k := range secretFields(p) {
		if s, _ := m[k].(string); s != "" {
			m[k] = secretMask
		}
	}
	out, _ := json.Marshal(m)
	return out
}

// MergeSecrets fills secret fields that are empty or still masked in next
// with their values from prev, so the dashboard can save a config without
// re-entering keys it never received.
func MergeSecrets(id string, prev, next json.RawMessage) (json.RawMessage, error) {
	p, err := Get(id)
	if err != nil {
		return nil, err
	}
	var n map[string]any
	if err := json.Unmarshal(next, &n); err != nil {
		return nil, fmt.Errorf("invalid provider_config: %w", err)
	}
	var o map[string]any
	_ = json.Unmarshal(prev, &o)
	for _, k := range secretFields(p) {
		if s, _ := n[k].(string); s == "" || s == secretMask {
			n[k] = o[k]
		}
	}
	return json.Marshal(n)
}
