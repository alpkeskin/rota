package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type targetArgs struct {
	Country string `json:"country,omitempty" jsonschema:"two-letter country code, e.g. us"`
	City    string `json:"city,omitempty" jsonschema:"city name in lower case with underscores, e.g. new_york; needs country"`
	Session string `json:"session,omitempty" jsonschema:"sticky session id (letters and digits): the same id keeps the same exit IP"`
	TTL     string `json:"ttl,omitempty" jsonschema:"how long the sticky session lasts, e.g. 30m; needs session"`
}

type proxyOut struct {
	URL      string `json:"url" jsonschema:"proxy URL with credentials, ready for HTTP clients"`
	Server   string `json:"server" jsonschema:"proxy server without credentials (for browsers like Playwright)"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// proxyURL is the caller's proxy-port URL with the target in the username.
func proxyURL(c Caller, seg, hostPort string) *url.URL {
	return &url.URL{Scheme: "http", User: url.UserPassword(c.Username+seg, c.Password), Host: hostPort}
}

func addGetProxy(s *sdk.Server, d Deps, r *http.Request) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "get_proxy",
		Description: "Returns a Rota proxy URL for your own HTTP client or browser (Playwright, requests, curl). " +
			"Optional targeting: country, city (needs country), session (sticky exit IP) and ttl (needs session). " +
			"Targeting works only through pools with residential gateways that support it.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, a targetArgs) (*sdk.CallToolResult, proxyOut, error) {
		c, ok := CallerFrom(ctx)
		if !ok {
			return nil, proxyOut{}, errors.New("not signed in")
		}
		seg, err := targetSegments(a.Country, a.City, a.Session, a.TTL)
		if err != nil {
			return nil, proxyOut{}, err
		}
		hp := proxyHostPort(r, d.PublicProxyAddr, d.ProxyPort)
		u := proxyURL(c, seg, hp)
		out := proxyOut{URL: u.String(), Server: "http://" + hp, Username: c.Username + seg, Password: c.Password}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: out.URL}}}, out, nil
	})
}
