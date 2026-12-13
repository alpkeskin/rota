package providers

import (
	"slices"
	"testing"
)

func TestTemplate(t *testing.T) {
	for _, tc := range []struct {
		src  string
		vals map[string]string
		want string
	}{
		{"{username}[-country-{country}][-session-{session}]", map[string]string{"username": "u", "country": "us"}, "u-country-us"},
		{"{username}[-country-{country}][-session-{session}]", map[string]string{"username": "u"}, "u"},
		{"{username}-cc-{COUNTRY}", map[string]string{"username": "u", "COUNTRY": "US"}, "u-cc-US"},
		{"a[[x]]b{{y}}", nil, "a[x]b{y}"},
		{"[{country}.]gate.example.com:7000", map[string]string{"country": "de"}, "de.gate.example.com:7000"},
	} {
		tp, err := parseTemplate(tc.src)
		if err != nil {
			t.Fatalf("parseTemplate(%q): %v", tc.src, err)
		}
		if got := tp.Render(tc.vals); got != tc.want {
			t.Errorf("Render(%q, %v) = %q, want %q", tc.src, tc.vals, got, tc.want)
		}
	}
	tp, _ := parseTemplate("{username}[-c-{country}]x{password}")
	if got := tp.Placeholders(); !slices.Equal(got, []string{"username", "country", "password"}) {
		t.Errorf("Placeholders = %v", got)
	}
	if got := tp.Required(); !slices.Equal(got, []string{"username", "password"}) {
		t.Errorf("Required = %v", got)
	}
	for _, ok := range []string{"[{country}.{COUNTRY}]", "[{username}-s-{session}]", "[-t-{ttl_minutes}-{ttl_seconds}]"} {
		if _, err := parseTemplate(ok); err != nil {
			t.Errorf("parseTemplate(%q): %v", ok, err)
		}
	}
	// Mixed target keys in one optional segment would drop a key the client
	// set (country without city, session without ttl), so they are refused.
	for _, bad := range []string{"{nope}", "{username", "[a", "a]", "[a[b]]", "[{country}",
		"[-c-{country}-city-{city}]", "{username}[-session-{session}-sesstime-{ttl_minutes}]"} {
		if _, err := parseTemplate(bad); err == nil {
			t.Errorf("parseTemplate(%q) must fail", bad)
		}
	}
}
