package providers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// registerForTest registers p for the duration of t.
func registerForTest(t *testing.T, p Provider) {
	t.Helper()
	Register(p)
	t.Cleanup(func() { delete(registry, p.Info().ID) })
}

type fakeTargeter struct{ fakeProvider }

func (fakeTargeter) Targeting(json.RawMessage) (*Targeting, error) {
	return &Targeting{Keys: []string{KeyCountry}, Apply: func(u Upstream, _ Target) (Upstream, error) { return u, nil }}, nil
}

type fakeBalancer struct{ fakeProvider }

func (fakeBalancer) Balance(context.Context, json.RawMessage) ([]Meter, error) { return nil, nil }

func TestSupports(t *testing.T) {
	tg := &Targeting{Keys: []string{KeyCountry, KeySession}, MaxTTL: 24 * time.Hour}
	for _, tc := range []struct {
		t    Target
		want []string
	}{
		{Target{Country: "us"}, nil},
		{Target{Country: "us", City: "x"}, []string{KeyCity}},
		{Target{Session: "a", TTL: 48 * time.Hour}, []string{KeyTTL}},
	} {
		if got := tg.Supports(tc.t); !slices.Equal(got, tc.want) {
			t.Errorf("Supports(%+v) = %v, want %v", tc.t, got, tc.want)
		}
	}
	withTTL := &Targeting{Keys: []string{KeySession, KeyTTL}, MaxTTL: 24 * time.Hour}
	if got := withTTL.Supports(Target{Session: "a", TTL: time.Hour}); got != nil {
		t.Errorf("ttl within MaxTTL must be supported, got %v", got)
	}
	noTTL := &Targeting{Keys: []string{KeySession, KeyTTL}}
	if got := noTTL.Supports(Target{Session: "a", TTL: time.Minute}); !slices.Equal(got, []string{KeyTTL}) {
		t.Errorf("MaxTTL 0 must reject ttl, got %v", got)
	}
}

func TestCapabilitiesComputed(t *testing.T) {
	tgt := fakeTargeter{fakeProvider{Info{ID: "zz-fake-target", Name: "T", Website: "https://example.com"}}}
	bal := fakeBalancer{fakeProvider{Info{ID: "zz-fake-balance", Name: "B", Website: "https://example.com"}}}
	plain := fakeProvider{Info{ID: "zz-fake-plain", Name: "P", Website: "https://example.com"}}
	registerForTest(t, tgt)
	registerForTest(t, bal)
	registerForTest(t, plain)

	for _, tc := range []struct {
		p    Provider
		want []string
	}{{tgt, []string{"targeting"}}, {bal, []string{"balance"}}, {plain, []string{}}} {
		if got := InfoOf(tc.p).Capabilities; !slices.Equal(got, tc.want) {
			t.Errorf("%s: capabilities %v, want %v", tc.p.Info().ID, got, tc.want)
		}
	}
	for _, info := range List() {
		if info.ID == "zz-fake-target" && !slices.Equal(info.Capabilities, []string{"targeting"}) {
			t.Errorf("List must fill capabilities, got %v", info.Capabilities)
		}
	}
	if tg, err := TargetingFor("zz-fake-target", nil); err != nil || tg == nil {
		t.Errorf("TargetingFor(targeter) = %v, %v", tg, err)
	}
	for _, id := range []string{"", "zz-fake-plain", "nope"} {
		if tg, err := TargetingFor(id, nil); tg != nil || err != nil {
			t.Errorf("TargetingFor(%q) = %v, %v; want nil, nil", id, tg, err)
		}
	}
}
