package providers

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseTargetUsername(t *testing.T) {
	ok := []struct {
		in, base string
		want     Target
	}{
		{"scraper-01", "scraper-01", Target{}},
		{"scraper-01-country-US-session-abc", "scraper-01", Target{Country: "us", Session: "abc"}},
		{"a-country-gb-city-new_york-session-X9-ttl-30m", "a", Target{Country: "gb", City: "new_york", Session: "X9", TTL: 30 * time.Minute}},
		{"a-ttl-2h-session-z", "a", Target{Session: "z", TTL: 2 * time.Hour}},
	}
	for _, tc := range ok {
		base, got, err := ParseTargetUsername(tc.in)
		if err != nil || base != tc.base || got != tc.want {
			t.Errorf("%q: got (%q, %+v, %v), want (%q, %+v)", tc.in, base, got, err, tc.base, tc.want)
		}
	}
	bad := []struct{ in, key string }{
		{"a-country-usa", "country"},
		{"a-city-paris", "city"},
		{"a-ttl-30m", "ttl"},
		{"a-session-ab-cd!", "session"},
		{"a-country-us-country-de", "country"},
		{"a-ttl-0m-session-x", "ttl"},
		{"a-session-" + strings.Repeat("a", 65), "session"},
		{"a-country-us-", "country"},
		{"a-session-x-ttl-30s", "ttl"},
	}
	for _, tc := range bad {
		_, _, err := ParseTargetUsername(tc.in)
		var se *TargetSyntaxError
		if !errors.As(err, &se) || se.Key != tc.key {
			t.Errorf("%q: err %v, want TargetSyntaxError for %q", tc.in, err, tc.key)
			continue
		}
		if !strings.Contains(err.Error(), tc.key) {
			t.Errorf("%q: message %q should name %q", tc.in, err, tc.key)
		}
	}
}

func TestHasTargetSegment(t *testing.T) {
	for in, want := range map[string]bool{
		"x-city-y": true, "bob-ttl-1": true,
		"scraper-01": false, "citywide": false, "my-session": false,
	} {
		if got := HasTargetSegment(in); got != want {
			t.Errorf("HasTargetSegment(%q) = %v, want %v", in, got, want)
		}
	}
}
