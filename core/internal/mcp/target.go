package mcp

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/alpkeskin/rota/core/internal/providers"
)

// targetSegments turns tool arguments into Rota's username target suffix
// ("-country-us-session-abc-ttl-30m"), checked by the proxy port's own parser.
func targetSegments(country, city, session, ttl string) (string, error) {
	country, city = strings.ToLower(country), strings.ToLower(city)
	var b strings.Builder
	for _, kv := range [][2]string{{"country", country}, {"city", city}, {"session", session}, {"ttl", ttl}} {
		if kv[1] != "" {
			b.WriteString("-" + kv[0] + "-" + kv[1])
		}
	}
	seg := b.String()
	if seg == "" {
		return "", nil
	}
	_, t, err := providers.ParseTargetUsername("x" + seg)
	if err != nil {
		return "", err
	}
	// A value holding another key ("x-session-y") parses as two keys.
	if t.Country != country {
		return "", fmt.Errorf("invalid country: %q", country)
	}
	if t.City != city {
		return "", fmt.Errorf("invalid city: %q", city)
	}
	if t.Session != session {
		return "", fmt.Errorf("invalid session: %q", session)
	}
	return seg, nil
}

// proxyHostPort is the address agents reach the proxy port at: publicAddr when
// set, else the host the MCP request came in on with the proxy port.
func proxyHostPort(r *http.Request, publicAddr string, proxyPort int) string {
	if publicAddr != "" {
		return publicAddr
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return net.JoinHostPort(host, strconv.Itoa(proxyPort))
}
