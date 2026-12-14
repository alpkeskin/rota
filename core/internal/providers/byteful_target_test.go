package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
)

func bytefulTargeting(t *testing.T) *Targeting {
	t.Helper()
	tg, err := (&byteful{}).Targeting(json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["residential"]}`))
	if err != nil || tg == nil {
		t.Fatalf("Targeting = %v, %v", tg, err)
	}
	return tg
}

func TestBytefulApply(t *testing.T) {
	tg := bytefulTargeting(t)
	if !slices.Equal(tg.Keys, TargetKeys) || tg.MaxTTL != 24*time.Hour {
		t.Fatalf("keys %v, max ttl %v", tg.Keys, tg.MaxTTL)
	}
	for _, tc := range []struct {
		user string
		t    Target
		want string
	}{
		{"alice", Target{"us", "charlotte", "abc", 30 * time.Minute}, "alice_c_us_city_charlotte_s_abc_ttl_30m"},
		{"1_oGDQZ_c_de_m_general", Target{Country: "us"}, "1_oGDQZ_c_us_m_general"},
		{"1_oGDQZ_c_de_m_general", Target{Session: "x"}, "1_oGDQZ_c_de_s_x_m_general"},
		{"1_oGDQZ_c_gb_city_norwich_m_general_s_DDIN", Target{Session: "q", TTL: 2 * time.Hour}, "1_oGDQZ_c_gb_city_norwich_s_q_ttl_2h_m_general"},
		{"1_c_c_gb", Target{Country: "fr"}, "1_c_c_fr"},
		{"alice", Target{Session: "a", TTL: 90 * time.Minute}, "alice_s_a_ttl_90m"},
		{"alice", Target{Session: "a", TTL: 61 * time.Second}, "alice_s_a_ttl_2m"},
		{"u_c_us_city_new_york", Target{Session: "z"}, "u_c_us_city_new_york_s_z"},
		{"1_oGDQZ_c_gb_city_norwich_m_general", Target{Country: "us"}, "1_oGDQZ_c_us_m_general"},
		{"u_c_us_state_texas_zip_73301_asn_7922_m_general", Target{Country: "de"}, "u_c_de_m_general"},
	} {
		in := Upstream{Address: "residential.byteful.com:8765", Username: tc.user, Password: "p"}
		got, err := tg.Apply(in, tc.t)
		if err != nil || got.Username != tc.want || got.Password != "p" || got.Address != in.Address {
			t.Errorf("Apply(%q, %+v) = %+v, %v; want username %q", tc.user, tc.t, got, err, tc.want)
		}
	}
}

func TestBytefulTargetable(t *testing.T) {
	tg := bytefulTargeting(t)
	for addr, want := range map[string]bool{
		"residential.byteful.com:8765": true,
		"mobile.byteful.com:15678":     true,
		"1.2.3.4:6000":                 false,
	} {
		if got := tg.Targetable(Upstream{Address: addr}); got != want {
			t.Errorf("Targetable(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestBytefulFetchMobile(t *testing.T) {
	body, err := os.ReadFile("testdata/byteful_mobile_list.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/mobile/list" || q.Get("list_count") != "1" || q.Get("list_session_type") != "rotating" ||
			q.Get("list_format") != "http" || q.Get("country_id") != "us" {
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Write(body)
	}))
	defer srv.Close()
	b := &byteful{baseURL: srv.URL + "/", client: srv.Client(), backoff: time.Millisecond}
	cfg := json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["mobile"],"country":"us"}`)
	if err := b.Validate(cfg); err != nil {
		t.Fatalf("mobile must be a valid proxy type: %v", err)
	}
	lines, err := b.Fetch(context.Background(), cfg)
	if err != nil || len(lines) != 1 || lines[0] != "socks5h://1_oGDQZ_c_gb_city_norwich_m_general_s_DDINPY7TQ0781XEO:vxqaFAA99F@mobile.byteful.com:15678" {
		t.Fatalf("Fetch = %v, %v", lines, err)
	}
	want := []string{"residential.byteful.com:8765|socks5", "mobile.byteful.com:15678|socks5"}
	both := json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["residential","mobile"],"protocol":"socks5"}`)
	if got := b.ExclusiveKeys(both); !slices.Equal(got, want) {
		t.Errorf("ExclusiveKeys = %v, want %v", got, want)
	}
}
