package providers

import (
	"fmt"
	"slices"
	"strings"
)

// Template placeholders the Custom gateway understands.
var templatePlaceholders = []string{"username", "password", "country", "COUNTRY", "city", "session", "ttl_minutes", "ttl_seconds"}

// placeholderKey maps a target placeholder to its target key ("" for
// username and password).
func placeholderKey(ph string) string {
	switch ph {
	case "country", "COUNTRY":
		return KeyCountry
	case "city":
		return KeyCity
	case "session":
		return KeySession
	case "ttl_minutes", "ttl_seconds":
		return KeyTTL
	}
	return ""
}

// tmplItem is literal text, or a placeholder when ph is set.
type tmplItem struct{ lit, ph string }

// tmplPiece is a run of items; an optional piece is emitted only when every
// placeholder in it has a value.
type tmplPiece struct {
	optional bool
	items    []tmplItem
}

// tmpl is a parsed template such as "{username}[-country-{country}]".
// [ ] marks an optional segment (no nesting); [[ ]] {{ }} are literal.
type tmpl struct{ pieces []tmplPiece }

func parseTemplate(s string) (*tmpl, error) {
	t := &tmpl{}
	cur := tmplPiece{}
	var lit strings.Builder
	flushLit := func() {
		if lit.Len() > 0 {
			cur.items = append(cur.items, tmplItem{lit: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c == '[' || c == ']' || c == '{' || c == '}') && i+1 < len(s) && s[i+1] == c {
			lit.WriteByte(c)
			i++
			continue
		}
		switch c {
		case '[':
			if cur.optional {
				return nil, fmt.Errorf("template %q: optional segments can't nest", s)
			}
			flushLit()
			t.pieces = append(t.pieces, cur)
			cur = tmplPiece{optional: true}
		case ']':
			if !cur.optional {
				return nil, fmt.Errorf("template %q: unmatched ]", s)
			}
			flushLit()
			t.pieces = append(t.pieces, cur)
			cur = tmplPiece{}
		case '{':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				return nil, fmt.Errorf("template %q: unclosed {", s)
			}
			ph := s[i+1 : i+end]
			if !slices.Contains(templatePlaceholders, ph) {
				return nil, fmt.Errorf("template %q: unknown placeholder {%s}", s, ph)
			}
			flushLit()
			cur.items = append(cur.items, tmplItem{ph: ph})
			i += end
		case '}':
			return nil, fmt.Errorf("template %q: unmatched }", s)
		default:
			lit.WriteByte(c)
		}
	}
	if cur.optional {
		return nil, fmt.Errorf("template %q: unclosed [", s)
	}
	flushLit()
	t.pieces = append(t.pieces, cur)
	// An optional segment renders only when all its values are set, so two
	// target keys in one segment would drop a key the client asked for
	// (country without city, session without ttl).
	for _, p := range t.pieces {
		var keys []string
		for _, it := range p.items {
			if k := placeholderKey(it.ph); p.optional && k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		if len(keys) > 1 {
			return nil, fmt.Errorf("template %q: put %s in separate [ ] segments", s, strings.Join(keys, " and "))
		}
	}
	return t, nil
}

// Render fills the template; missing or empty values drop their optional
// segment and render empty elsewhere.
func (t *tmpl) Render(v map[string]string) string {
	var b strings.Builder
	for _, p := range t.pieces {
		if p.optional && slices.ContainsFunc(p.items, func(it tmplItem) bool { return it.ph != "" && v[it.ph] == "" }) {
			continue
		}
		for _, it := range p.items {
			if it.ph != "" {
				b.WriteString(v[it.ph])
			} else {
				b.WriteString(it.lit)
			}
		}
	}
	return b.String()
}

// Placeholders returns the placeholders used, in order of first use.
func (t *tmpl) Placeholders() []string { return t.placeholders(func(tmplPiece) bool { return true }) }

// Required returns the placeholders outside optional segments.
func (t *tmpl) Required() []string {
	return t.placeholders(func(p tmplPiece) bool { return !p.optional })
}

func (t *tmpl) placeholders(keep func(tmplPiece) bool) []string {
	var out []string
	for _, p := range t.pieces {
		if !keep(p) {
			continue
		}
		for _, it := range p.items {
			if it.ph != "" && !slices.Contains(out, it.ph) {
				out = append(out, it.ph)
			}
		}
	}
	return out
}
