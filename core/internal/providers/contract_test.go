package providers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

var knownFieldTypes = map[FieldType]bool{
	FieldText: true, FieldSecret: true, FieldSelect: true, FieldMultiSelect: true,
	FieldCountry: true, FieldNumber: true, FieldBool: true,
}

// TestProviderContract holds every registered provider to the rules the
// dashboard and the source API rely on. A new provider gets it for free.
func TestProviderContract(t *testing.T) {
	infos := List()
	if len(infos) == 0 {
		t.Fatal("no providers registered")
	}
	for _, info := range infos {
		t.Run(info.ID, func(t *testing.T) {
			if info.ID == "" || info.Name == "" || info.Website == "" {
				t.Fatalf("ID, Name and Website are required: %+v", info)
			}
			seen := map[string]bool{}
			secrets := map[string]any{}
			for _, f := range info.Fields {
				if f.Key == "" || f.Label == "" {
					t.Errorf("field needs key and label: %+v", f)
				}
				if seen[f.Key] {
					t.Errorf("duplicate field key %q", f.Key)
				}
				seen[f.Key] = true
				if !knownFieldTypes[f.Type] {
					t.Errorf("field %q: unknown type %q", f.Key, f.Type)
				}
				if (f.Type == FieldSelect || f.Type == FieldMultiSelect) && len(f.Options) == 0 {
					t.Errorf("field %q: %s needs options", f.Key, f.Type)
				}
				if f.Type == FieldSecret {
					secrets[f.Key] = "s3cret"
				}
			}
			if _, ok := Logo(info.ID); info.Sponsor && !ok {
				t.Errorf("sponsor needs logos/%s.svg", info.ID)
			}
			p, err := Get(info.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Validate(json.RawMessage(`{}`)); err == nil {
				t.Error("Validate({}) must reject an empty config")
			}
			if tp, ok := p.(Targeter); ok {
				checkTargeter(t, tp, exampleConfig(t, info.ID))
			}
			raw, _ := json.Marshal(secrets)
			var red map[string]any
			_ = json.Unmarshal(Redact(info.ID, raw), &red)
			for k := range secrets {
				if red[k] != secretMask {
					t.Errorf("secret %q not redacted: %v", k, red[k])
				}
			}
		})
	}
}

// exampleConfig is a valid config per provider, for capability checks.
func exampleConfig(t *testing.T, id string) json.RawMessage {
	cfg, ok := map[string]string{
		"byteful":    `{"public_key":"a","private_key":"b","proxy_types":["residential","mobile"]}`,
		"evomi":      `{"api_key":"a","proxy_types":["residential","mobile"]}`,
		"gateway":    gatewayExample,
		"rapidproxy": `{"username":"a","password":"b"}`,
	}[id]
	if !ok {
		t.Fatalf("add an exampleConfig case for %q", id)
	}
	return json.RawMessage(cfg)
}

// checkTargeter: declared keys are Rota's, a zero target changes nothing, and
// Apply is deterministic.
func checkTargeter(t *testing.T, tp Targeter, cfg json.RawMessage) {
	tg, err := tp.Targeting(cfg)
	if err != nil || tg == nil {
		t.Fatalf("Targeting(example) = %v, %v", tg, err)
	}
	for _, k := range tg.Keys {
		if !slices.Contains(TargetKeys, k) {
			t.Errorf("key %q is not in TargetKeys", k)
		}
	}
	u := Upstream{Address: "gw.example.com:8000", Username: "user", Password: "pass"}
	if got, err := tg.Apply(u, Target{}); err != nil || got != u {
		t.Errorf("Apply(zero target) = %+v, %v; want unchanged", got, err)
	}
	full := Target{Country: "us", City: "new_york", Session: "abc123", TTL: 30 * time.Minute}
	a, errA := tg.Apply(u, full)
	b, errB := tg.Apply(u, full)
	if a != b || (errA == nil) != (errB == nil) {
		t.Errorf("Apply is not deterministic: %+v / %+v", a, b)
	}
}

type fakeProvider struct{ info Info }

func (f fakeProvider) Info() Info                     { return f.info }
func (f fakeProvider) Validate(json.RawMessage) error { return nil }
func (f fakeProvider) Fetch(context.Context, json.RawMessage) ([]string, error) {
	return nil, nil
}

func TestListOrder(t *testing.T) {
	Register(fakeProvider{Info{ID: "aa-test", Name: "AA Test", Website: "https://example.com"}})
	t.Cleanup(func() { delete(registry, "aa-test") })

	infos := List()
	if infos[0].ID != "byteful" || infos[1].ID != "evomi" || infos[2].ID != "rapidproxy" {
		t.Fatalf("sponsors must come first by name, got %q, %q, %q", infos[0].ID, infos[1].ID, infos[2].ID)
	}
	if infos[3].ID != "aa-test" {
		t.Fatalf("non-sponsors follow by name, got %q", infos[3].ID)
	}
}

func TestRegisterRejectsEmptyID(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Register with empty ID did not panic")
		}
	}()
	Register(fakeProvider{})
}
