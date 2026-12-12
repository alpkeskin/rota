package providers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

const gatewayExample = `{"address":"gate.example.com:7000","protocol":"http","username":"user","password":"pw",
 "username_template":"{username}[-country-{country}][-city-{city}][-session-{session}][-sesstime-{ttl_minutes}]",
 "password_template":"{password}[_country-{country}][_session-{session}][_lifetime-{ttl_minutes}m]"}`

func TestGatewayValidate(t *testing.T) {
	g := &gateway{}
	if err := g.Validate(json.RawMessage(gatewayExample)); err != nil {
		t.Fatalf("spec example rejected: %v", err)
	}
	addr := `{"address":"gate.example.com:7000","protocol":"socks5","address_template":"[{country}.]gate.example.com:7000"}`
	if err := g.Validate(json.RawMessage(addr)); err != nil {
		t.Fatalf("address template example rejected: %v", err)
	}
	for _, bad := range []string{
		`{"protocol":"http"}`,
		`{"address":"gate.example.com","protocol":"http"}`,
		`{"address":"gate.example.com:7000","protocol":"https"}`,
		`{"address":"gate.example.com:7000","protocol":"ftp"}`,
		`{"address":"gate.example.com:7000","protocol":"socks4"}`,
		`{"address":"gate.example.com:7000","protocol":"http","username_template":"{username}-country-{country}"}`,
		`{"address":"gate.example.com:7000","protocol":"http","username_template":"{nope}"}`,
		`{"address":"gate.example.com:7000","protocol":"http","address_template":"[{country}.]gate.example.com"}`,
		`{"address":"gate.example.com:7000","protocol":"http","max_ttl_minutes":-1}`,
	} {
		if err := g.Validate(json.RawMessage(bad)); err == nil {
			t.Errorf("Validate(%s) must fail", bad)
		}
	}
}

func TestGatewayTargeting(t *testing.T) {
	g := &gateway{}
	tg, err := g.Targeting(json.RawMessage(gatewayExample))
	if err != nil || tg == nil {
		t.Fatalf("Targeting = %v, %v", tg, err)
	}
	if !slices.Equal(tg.Keys, TargetKeys) || tg.MaxTTL != 1440*time.Minute {
		t.Errorf("keys %v max %v", tg.Keys, tg.MaxTTL)
	}
	in := Upstream{Address: "gate.example.com:7000", Username: "user", Password: "pw"}
	got, err := tg.Apply(in, Target{Country: "us", Session: "abc", TTL: 30 * time.Minute})
	if err != nil || got.Username != "user-country-us-session-abc-sesstime-30" ||
		got.Password != "pw_country-us_session-abc_lifetime-30m" || got.Address != in.Address {
		t.Errorf("Apply = %+v, %v", got, err)
	}

	upper, _ := g.Targeting(json.RawMessage(`{"address":"g:1","protocol":"http","username_template":"{username}[-cc-{COUNTRY}][-t-{ttl_seconds}][-s-{session}]","max_ttl_minutes":60}`))
	if !slices.Equal(upper.Keys, []string{KeyCountry, KeySession, KeyTTL}) || upper.MaxTTL != time.Hour {
		t.Errorf("keys %v max %v", upper.Keys, upper.MaxTTL)
	}
	got, _ = upper.Apply(Upstream{Address: "g:1", Username: "u", Password: "p"}, Target{Country: "us", Session: "s1", TTL: 2 * time.Minute})
	if got.Username != "u-cc-US-t-120-s-s1" || got.Password != "p" {
		t.Errorf("COUNTRY/ttl_seconds Apply = %+v", got)
	}

	if tg, err := g.Targeting(json.RawMessage(`{"address":"g:1","protocol":"http"}`)); tg != nil || err != nil {
		t.Errorf("plain gateway must not be targetable: %v, %v", tg, err)
	}

	lines, err := g.Fetch(context.Background(), json.RawMessage(`{"address":"g:1","protocol":"socks5","username":"a@b","password":"p:w"}`))
	if err != nil || !slices.Equal(lines, []string{"socks5://a%40b:p%3Aw@g:1"}) {
		t.Errorf("Fetch = %v, %v", lines, err)
	}
	if got := g.ExclusiveKeys(json.RawMessage(`{"address":"Gate.Example.com:7000","protocol":"http"}`)); !slices.Equal(got, []string{"gate.example.com:7000|http"}) {
		t.Errorf("ExclusiveKeys = %v", got)
	}
}
