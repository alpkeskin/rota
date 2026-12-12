package providers

import (
	"context"
	"encoding/json"
	"testing"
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
			if _, ok := Logo(info.ID); !ok {
				t.Errorf("missing logos/%s.svg", info.ID)
			}
			p, err := Get(info.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Validate(json.RawMessage(`{}`)); err == nil {
				t.Error("Validate({}) must reject an empty config")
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
	if infos[0].ID != "byteful" {
		t.Fatalf("sponsor must come first, got %q", infos[0].ID)
	}
	if infos[1].ID != "aa-test" {
		t.Fatalf("non-sponsors follow by name, got %q", infos[1].ID)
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
