// Package providers holds integrations with commercial proxy providers.
//
// A provider is a kind of proxy source: instead of downloading a plain-text
// list from a URL, the source service asks the provider for proxy lines and
// runs them through the same import pipeline (upsert, geo, pool sync,
// cleanup). Adding a provider means one file that implements Provider and
// calls Register from init().
package providers

import (
	"context"
	"encoding/json"
	"fmt"
)

// Provider fetches proxies from a provider's API.
type Provider interface {
	// Validate checks a config before it is saved.
	Validate(cfg json.RawMessage) error
	// Fetch returns proxy lines in any form the source parser accepts
	// (host:port, host:port:user:pass, scheme://user:pass@host:port, ...).
	Fetch(ctx context.Context, cfg json.RawMessage) ([]string, error)
	// SecretFields lists top-level config keys that are write-only: they are
	// masked in API responses and kept when an update leaves them empty.
	SecretFields() []string
}

// Exclusive is implemented by providers whose config can claim something only
// one source may own. Two sources of the same provider whose non-empty keys
// match are refused.
type Exclusive interface {
	ExclusiveKey(cfg json.RawMessage) string
}

var registry = map[string]Provider{}

// Register makes a provider available under id. Call it from init().
func Register(id string, p Provider) {
	if _, dup := registry[id]; dup {
		panic("providers: duplicate id " + id)
	}
	registry[id] = p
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
	for _, k := range p.SecretFields() {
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
	for _, k := range p.SecretFields() {
		if s, _ := n[k].(string); s == "" || s == secretMask {
			n[k] = o[k]
		}
	}
	return json.Marshal(n)
}
