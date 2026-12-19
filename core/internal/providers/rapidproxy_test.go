package providers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestRapidproxyFetch(t *testing.T) {
	r := &rapidproxy{}
	for cfg, want := range map[string]string{
		`{"username":"sub","password":"p@:w"}`:                                                "http://sub-residential-global:p%40%3Aw@us.rapidproxy.io:5001",
		`{"username":"sub","password":"pw","server":"eu","protocol":"socks5","country":"de"}`: "socks5://sub-residential-DE:pw@eu.rapidproxy.io:5001",
	} {
		lines, err := r.Fetch(context.Background(), json.RawMessage(cfg))
		if err != nil || !slices.Equal(lines, []string{want}) {
			t.Errorf("Fetch(%s) = %q, %v; want %q", cfg, lines, err, want)
		}
	}
	for _, cfg := range []string{
		`{"username":"sub"}`,
		`{"password":"pw"}`,
		`{"username":"sub","password":"pw","server":"sg"}`,
		`{"username":"sub","password":"pw","protocol":"https"}`,
		`{"username":"sub","password":"pw","country":"DEU"}`,
	} {
		if err := r.Validate(json.RawMessage(cfg)); err == nil {
			t.Errorf("Validate(%s) must fail", cfg)
		}
	}
	got := r.ExclusiveKeys(json.RawMessage(`{"username":"a","password":"b","server":"as","protocol":"socks5"}`))
	if want := []string{"as.rapidproxy.io:5001|socks5"}; !slices.Equal(got, want) {
		t.Errorf("ExclusiveKeys = %q, want %q", got, want)
	}
}

func TestRapidproxyApply(t *testing.T) {
	gw := Upstream{Address: "us.rapidproxy.io:5001", Username: "my-residential-x-residential-DE", Password: "pw"}
	const acct = "my-residential-x-residential-"
	for _, tc := range []struct {
		t    Target
		want string
	}{
		{Target{}, acct + "DE"},
		{Target{Country: "us", City: "new_york"}, acct + "US-city-NewYork"},
		{Target{Session: "12345678"}, acct + "DE-session-12345678-stime-10"},
		{Target{Session: "abc", TTL: 90 * time.Second}, acct + "DE-session-" + rapidproxySessionID("abc") + "-stime-2"},
	} {
		got, err := rapidproxyApply(gw, tc.t)
		if err != nil || got.Username != tc.want || got.Password != "pw" {
			t.Errorf("Apply(%+v) = %+v, %v; want %q", tc.t, got, err, tc.want)
		}
	}
	if id := rapidproxySessionID("abc"); !rapidproxySession.MatchString(id) || id == rapidproxySessionID("abd") {
		t.Errorf("hashed session %q must be 8 digits and differ per id", id)
	}
}
