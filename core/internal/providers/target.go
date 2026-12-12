package providers

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Target is a request for a specific exit. Empty fields mean "no preference".
type Target struct {
	Country string        // ISO 3166-1 alpha-2, lower case
	City    string        // [a-z0-9_]+, lower case
	Session string        // [A-Za-z0-9]{1,64}
	TTL     time.Duration // 0 = provider default; only with Session
}

// Rota's key vocabulary. Adding a key = a Target field, an entry here,
// parsing, and providers opting in. Clients never see provider syntax.
const (
	KeyCountry = "country"
	KeyCity    = "city"
	KeySession = "session"
	KeyTTL     = "ttl"
)

// TargetKeys lists every key a client may send, in canonical order.
var TargetKeys = []string{KeyCountry, KeyCity, KeySession, KeyTTL}

// IsZero reports whether t asks for nothing.
func (t Target) IsZero() bool { return t == Target{} }

// Keys returns the keys t sets, in TargetKeys order.
func (t Target) Keys() []string {
	var keys []string
	if t.Country != "" {
		keys = append(keys, KeyCountry)
	}
	if t.City != "" {
		keys = append(keys, KeyCity)
	}
	if t.Session != "" {
		keys = append(keys, KeySession)
	}
	if t.TTL != 0 {
		keys = append(keys, KeyTTL)
	}
	return keys
}

// TargetSyntaxError reports a malformed target in a proxy-auth username.
type TargetSyntaxError struct{ Key, Msg string }

func (e *TargetSyntaxError) Error() string { return "invalid " + e.Key + ": " + e.Msg }

var (
	countryRe = regexp.MustCompile(`^[a-z]{2}$`)
	cityRe    = regexp.MustCompile(`^[a-z0-9_]+$`)
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	ttlRe     = regexp.MustCompile(`^(\d+)([mh])$`)
)

// ValidCountry reports whether s is a lower-case ISO 3166-1 alpha-2 code.
func ValidCountry(s string) bool { return countryRe.MatchString(s) }

// ValidCity reports whether s is a city value Rota accepts.
func ValidCity(s string) bool { return cityRe.MatchString(s) }

// nextKey returns the index in s of the first "-<key>-" and that key, or -1.
func nextKey(s string) (int, string) {
	best, bestKey := -1, ""
	for _, k := range TargetKeys {
		if i := strings.Index(s, "-"+k+"-"); i >= 0 && (best < 0 || i < best) {
			best, bestKey = i, k
		}
	}
	return best, bestKey
}

// HasTargetSegment reports whether name contains "-<key>-" for a target key,
// which would make it ambiguous as a proxy-user name.
func HasTargetSegment(name string) bool { return TargetSegmentKey(name) != "" }

// TargetSegmentKey returns the first target key found as "-<key>-" in name,
// or "".
func TargetSegmentKey(name string) string {
	_, k := nextKey(name)
	return k
}

// ParseTargetUsername splits a proxy-auth username like
// "scraper-01-country-us-session-abc" into the base username and the target.
// A name with no "-<key>-" segment is returned unchanged with a zero Target.
func ParseTargetUsername(s string) (string, Target, error) {
	i, key := nextKey(s)
	if i < 0 {
		return s, Target{}, nil
	}
	base, rest := s[:i], s[i:]
	var t Target
	seen := map[string]bool{}
	for rest != "" {
		// rest starts with "-<key>-"; the value runs to the next "-<key>-".
		rest = rest[len(key)+2:]
		j, next := nextKey(rest)
		val := rest
		if j >= 0 {
			val = rest[:j]
		}
		if seen[key] {
			return "", Target{}, &TargetSyntaxError{key, "given twice"}
		}
		seen[key] = true
		if err := t.set(key, val); err != nil {
			return "", Target{}, err
		}
		if j < 0 {
			break
		}
		rest, key = rest[j:], next
	}
	if t.City != "" && t.Country == "" {
		return "", Target{}, &TargetSyntaxError{KeyCity, "needs country"}
	}
	if t.TTL != 0 && t.Session == "" {
		return "", Target{}, &TargetSyntaxError{KeyTTL, "needs session"}
	}
	return base, t, nil
}

func (t *Target) set(key, val string) error {
	switch key {
	case KeyCountry:
		v := strings.ToLower(val)
		if !ValidCountry(v) {
			return &TargetSyntaxError{key, fmt.Sprintf("%q is not a two-letter country code", val)}
		}
		t.Country = v
	case KeyCity:
		v := strings.ToLower(val)
		if !ValidCity(v) {
			return &TargetSyntaxError{key, fmt.Sprintf("%q may only use a-z, 0-9 and _", val)}
		}
		t.City = v
	case KeySession:
		if !sessionRe.MatchString(val) {
			return &TargetSyntaxError{key, "use 1 to 64 letters or digits"}
		}
		t.Session = val
	case KeyTTL:
		m := ttlRe.FindStringSubmatch(val)
		n := 0
		if m != nil {
			n, _ = strconv.Atoi(m[1])
		}
		if n < 1 {
			return &TargetSyntaxError{key, fmt.Sprintf("%q: use minutes or hours, e.g. 30m or 2h", val)}
		}
		unit := time.Minute
		if m[2] == "h" {
			unit = time.Hour
		}
		t.TTL = time.Duration(n) * unit
	}
	return nil
}
