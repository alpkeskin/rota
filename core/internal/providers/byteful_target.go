package providers

import (
	"encoding/json"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Byteful gateways take targeting as username segments
// (documentation.byteful.com/general/generating-residential-proxies):
// <id>_c_us_city_charlotte_s_abc_ttl_30m. Mobile uses the same segments.
var bytefulGateways = map[string]bool{"residential.byteful.com": true, "mobile.byteful.com": true}

// Targeting implements Targeter.
func (b *byteful) Targeting(json.RawMessage) (*Targeting, error) {
	return &Targeting{
		Keys:   TargetKeys,
		MaxTTL: 24 * time.Hour,
		Targetable: func(u Upstream) bool {
			host, _, _ := net.SplitHostPort(u.Address)
			return bytefulGateways[host]
		},
		Apply: bytefulApply,
	}, nil
}

type bytefulSeg struct{ key, val string }

var (
	bytefulOneToken = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	bytefulTTL      = regexp.MustCompile(`^\d+[mhd]$`)
)

// bytefulSplit parses a stored username from the right into the account id
// and its known segments, so underscores inside the id survive.
func bytefulSplit(user string) (string, []bytefulSeg) {
	tok := strings.Split(user, "_")
	end := len(tok) // tok[:end] is still unparsed
	var segs []bytefulSeg
	for end > 1 {
		if tok[end-1] == "smartpath" {
			segs = append(segs, bytefulSeg{key: "smartpath"})
			end--
			continue
		}
		found := false
		// Nearest key first; city and state values may span tokens (new_york).
		for k := end - 2; k >= 1; k-- {
			key := tok[k]
			if k != end-2 && key != "city" && key != "state" {
				continue
			}
			if bytefulValid(key, tok[k+1:end]) {
				segs = append(segs, bytefulSeg{key, strings.Join(tok[k+1:end], "_")})
				end, found = k, true
				break
			}
		}
		if !found {
			break
		}
	}
	// segs were collected right to left.
	for i, j := 0, len(segs)-1; i < j; i, j = i+1, j-1 {
		segs[i], segs[j] = segs[j], segs[i]
	}
	return strings.Join(tok[:end], "_"), segs
}

func bytefulValid(key string, vals []string) bool {
	switch key {
	case "c":
		return len(vals) == 1 && countryRe.MatchString(vals[0])
	case "ttl":
		return len(vals) == 1 && bytefulTTL.MatchString(vals[0])
	case "s", "zip", "asn", "m":
		return len(vals) == 1 && bytefulOneToken.MatchString(vals[0])
	case "city", "state":
		for _, v := range vals {
			if !bytefulOneToken.MatchString(v) {
				return false
			}
		}
		return len(vals) > 0
	}
	return false
}

func bytefulTTLValue(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m%60 == 0 {
		return strconv.Itoa(m/60) + "h"
	}
	return strconv.Itoa(m) + "m"
}

func bytefulApply(u Upstream, t Target) (Upstream, error) {
	if t.IsZero() {
		return u, nil
	}
	id, segs := bytefulSplit(u.Username)
	set := map[string]string{"c": t.Country, "city": t.City, "s": t.Session}
	if t.TTL > 0 {
		set["ttl"] = bytefulTTLValue(t.TTL)
	}
	// Targeted keys keep their stored value unless t sets them.
	var rest []bytefulSeg
	for _, s := range segs {
		// A new country drops the stored place inside the old one.
		if t.Country != "" && slices.Contains([]string{"city", "state", "zip", "asn"}, s.key) {
			continue
		}
		if v, targeted := set[s.key]; targeted || s.key == "ttl" {
			if v == "" {
				set[s.key] = s.val
			}
			continue
		}
		rest = append(rest, s)
	}
	var b strings.Builder
	b.WriteString(id)
	for _, k := range []string{"c", "city", "s", "ttl"} {
		if v := set[k]; v != "" {
			b.WriteString("_" + k + "_" + v)
		}
	}
	for _, s := range rest {
		b.WriteString("_" + s.key)
		if s.val != "" {
			b.WriteString("_" + s.val)
		}
	}
	u.Username = b.String()
	return u, nil
}
