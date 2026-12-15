package providers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Evomi gateways take targeting as password suffixes
// (docs.evomi.com/proxy-instructions/residential-proxies):
// <password>_country-us_city-new.york_session-abc123_lifetime-30.

// Targeting implements Targeter.
func (e *evomi) Targeting(json.RawMessage) (*Targeting, error) {
	return &Targeting{
		Keys:   TargetKeys,
		MaxTTL: 24 * time.Hour, // lifetime max 1440 minutes
		Targetable: func(u Upstream) bool {
			host, _, _ := net.SplitHostPort(u.Address)
			return evomiHosts[host]
		},
		Apply: evomiApply,
	}, nil
}

// evomiHosts recognises the rotating gateways; static IPs can't be targeted.
var evomiHosts = func() map[string]bool {
	m := map[string]bool{}
	for _, g := range evomiProducts {
		m[g.host] = true
	}
	return m
}()

var evomiSeg = regexp.MustCompile(`^[a-z]+-.+$`)

// evomiSession maps a Rota session id onto Evomi's 6 to 10 alphanumerics;
// ids outside that range are hashed so the same id keeps the same IP.
func evomiSession(s string) string {
	if len(s) >= 6 && len(s) <= 10 {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

func evomiApply(u Upstream, t Target) (Upstream, error) {
	if t.IsZero() {
		return u, nil
	}
	tok := strings.Split(u.Password, "_")
	end := 1 // tok[:end] is the account password
	for end < len(tok) && !evomiSeg.MatchString(tok[end]) {
		end++
	}
	set := map[string]string{"country": t.Country, "city": strings.ReplaceAll(t.City, "_", "."), "session": ""}
	if t.Session != "" {
		set["session"] = evomiSession(t.Session)
	}
	if t.TTL > 0 {
		set["lifetime"] = strconv.Itoa(int((t.TTL + time.Minute - 1) / time.Minute))
	}
	var rest []string
	for _, seg := range tok[end:] {
		key, val, _ := strings.Cut(seg, "-")
		// A new country drops the stored place inside the old one.
		if t.Country != "" && slices.Contains([]string{"city", "region", "isp"}, key) {
			continue
		}
		if v, targeted := set[key]; targeted || key == "lifetime" {
			if v == "" {
				set[key] = val
			}
			continue
		}
		rest = append(rest, seg)
	}
	var b strings.Builder
	b.WriteString(strings.Join(tok[:end], "_"))
	for _, k := range []string{"country", "city", "session", "lifetime"} {
		if v := set[k]; v != "" {
			b.WriteString("_" + k + "-" + v)
		}
	}
	for _, s := range rest {
		b.WriteString("_" + s)
	}
	u.Password = b.String()
	return u, nil
}
