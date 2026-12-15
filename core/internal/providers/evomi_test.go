package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// Shape of a live GET /public reply (2026-12-15), credentials replaced.
const evomiAccountJSON = `{"success":true,"products":{
 "rp":{"username":"u1","password":"pw1","balance_mb":1000,"endpoint":"premium-residential.evomi.com","ports":{"http":1000,"socks5":1002}},
 "rpc":{"username":"u2","password":"pw2","balance_mb":10000,"endpoint":"core-residential.evomi.com","ports":{"http":1000,"socks5":1002}},
 "mp":{"username":"u1","password":"pw3","balance_mb":5000.5,"endpoint":"mp.evomi.com","ports":{"http":3000,"socks5":3002}},
 "dcp":{"username":"u1","password":"pw4","balance_mb":10000,"endpoint":"dcp.evomi.com","ports":{"http":2000,"socks5":2002}},
 "static_residential":{"packages":[{"id":"1","username":"u1","expiryDate":"2026-12-21T18:53:00.926Z","status":"manual",
   "ips":[{"password":"spw","ipInfo":{"ip":"203.0.113.10","country":"US","onServer":9}}]}],
  "staticServerEndpoints":{"9":{"ip":"192.0.2.1","hostname":"isp-1.evomi.com"},"10":{"ip":"192.0.2.2","hostname":"isp-2.evomi.com"}},
  "ports":{"http":12345,"socks5":12346}}},"ownership_scope":"personal","active_team_id":null}`

func evomiServer(t *testing.T, body string) *evomi {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-apikey") != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"Invalid API key","success":false}`)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return &evomi{baseURL: srv.URL, client: srv.Client()}
}

func TestEvomiFetch(t *testing.T) {
	e := evomiServer(t, evomiAccountJSON)
	lines, err := e.Fetch(context.Background(), json.RawMessage(`{"api_key":"key","proxy_types":["residential","datacenter","static_residential"],"protocol":"socks5","country":"de"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"socks5://u1:pw1_country-de@premium-residential.evomi.com:1002",
		"socks5://u1:pw4_country-de@dcp.evomi.com:2002",
		"socks5://u1:203.0.113.10_spw@isp-1.evomi.com:12346",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}

	_, err = e.Fetch(context.Background(), json.RawMessage(`{"api_key":"bad","proxy_types":["mobile"]}`))
	if err == nil || err.Error() != "evomi: HTTP 401: Invalid API key" {
		t.Errorf("auth error = %v", err)
	}

	missing := evomiServer(t, `{"success":true,"products":{}}`)
	if _, err := missing.Fetch(context.Background(), json.RawMessage(`{"api_key":"key","proxy_types":["mobile"]}`)); err == nil {
		t.Error("a product the account lacks must be an error")
	}

	html := evomiServer(t, "<html>maintenance</html>")
	if _, err := html.Fetch(context.Background(), json.RawMessage(`{"api_key":"key","proxy_types":["mobile"]}`)); err == nil {
		t.Error("HTML 200 reply must be an error")
	}
}

func TestEvomiBalance(t *testing.T) {
	e := evomiServer(t, evomiAccountJSON)
	meters, err := e.Balance(context.Background(), json.RawMessage(`{"api_key":"key","proxy_types":["mobile","static_residential"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(meters) != 2 || meters[0].Key != "mp_bytes" || *meters[0].Value != 5_000_500_000 {
		t.Fatalf("meters = %+v", meters)
	}
	if m := meters[1]; m.Kind != MeterDate || !m.Date.Equal(time.Date(2026, 12, 21, 18, 53, 0, 926e6, time.UTC)) {
		t.Errorf("static meter = %+v", m)
	}
}

func TestEvomiValidateAndExclusive(t *testing.T) {
	e := &evomi{}
	for cfg, ok := range map[string]bool{
		`{"api_key":"a","proxy_types":["residential"]}`:               true,
		`{"api_key":"a","proxy_types":[]}`:                            false,
		`{"proxy_types":["residential"]}`:                             false,
		`{"api_key":"a","proxy_types":["isp"]}`:                       false,
		`{"api_key":"a","proxy_types":["mobile"],"country":"GBR"}`:    false,
		`{"api_key":"a","proxy_types":["mobile"],"protocol":"https"}`: false,
		`{"api_key":"a","proxy_types":["static_residential"]}`:        true,
	} {
		if err := e.Validate(json.RawMessage(cfg)); (err == nil) != ok {
			t.Errorf("Validate(%s) err=%v, want ok=%v", cfg, err, ok)
		}
	}
	got := e.ExclusiveKeys(json.RawMessage(`{"api_key":"a","proxy_types":["residential","static_residential","mobile"],"protocol":"socks5"}`))
	if want := []string{"premium-residential.evomi.com:1002|socks5", "mp.evomi.com:3002|socks5"}; !slices.Equal(got, want) {
		t.Errorf("ExclusiveKeys = %q, want %q", got, want)
	}
}

func TestEvomiApply(t *testing.T) {
	gw := Upstream{Address: "premium-residential.evomi.com:1000", Username: "u", Password: "pw_country-de_isp-x_adblock-1"}
	for _, tc := range []struct {
		t    Target
		want string
	}{
		{Target{}, "pw_country-de_isp-x_adblock-1"},
		{Target{Session: "abc123", TTL: 90 * time.Second}, "pw_country-de_session-abc123_lifetime-2_isp-x_adblock-1"},
		{Target{Country: "us", City: "new_york"}, "pw_country-us_city-new.york_adblock-1"},
		{Target{Session: "ab"}, "pw_country-de_session-" + evomiSession("ab") + "_isp-x_adblock-1"},
	} {
		got, err := evomiApply(gw, tc.t)
		if err != nil || got.Password != tc.want || got.Username != "u" {
			t.Errorf("Apply(%+v) = %q, %v; want %q", tc.t, got.Password, err, tc.want)
		}
	}
	if s := evomiSession(strings.Repeat("x", 64)); len(s) != 10 {
		t.Errorf("hashed session %q must be 10 chars", s)
	}
	tg, _ := (&evomi{}).Targeting(nil)
	if tg.Targetable(Upstream{Address: "isp-1.evomi.com:12345"}) || !tg.Targetable(gw) {
		t.Error("only rotating gateways are targetable")
	}
}
