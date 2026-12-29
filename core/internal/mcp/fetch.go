package mcp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	fetchTimeout   = 30 * time.Second
	fetchMaxBytes  = 5 << 20
	fetchRedirects = 5
)

// fetchTLS lets tests trust their own TLS sites; nil uses the system roots.
var fetchTLS *tls.Config

// checkHost lets tests fetch from their own loopback sites.
var checkHost = publicHost

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// publicHost refuses loopback, private, link-local (cloud metadata) and other
// non-public addresses: a page can talk an agent into fetching them, and an
// upstream proxy inside the operator's network would answer. Names are resolved
// by the upstream proxy, so one that points at a private address gets through.
func publicHost(host string) error {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	refused := fmt.Errorf("fetch_url does not open private or local addresses: %s", host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return refused
	}
	ip, err := netip.ParseAddr(h)
	if err != nil {
		// Resolvers also read 127.1, 2130706433 and 0x7f.1 as IPv4. No real
		// name ends in a numeric label.
		last := h[strings.LastIndex(h, ".")+1:]
		if _, err := strconv.ParseUint(last, 0, 64); err == nil || strings.Trim(last, "0123456789") == "" {
			return refused
		}
		return nil
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || cgnat.Contains(ip) {
		return refused
	}
	return nil
}

type fetchArgs struct {
	URL     string            `json:"url" jsonschema:"http or https URL to fetch"`
	Country string            `json:"country,omitempty" jsonschema:"two-letter country code of the exit IP, e.g. us"`
	City    string            `json:"city,omitempty" jsonschema:"city of the exit IP in lower case with underscores, e.g. new_york; needs country"`
	Session string            `json:"session,omitempty" jsonschema:"sticky session id (letters and digits): the same id keeps the same exit IP"`
	TTL     string            `json:"ttl,omitempty" jsonschema:"how long the sticky session lasts, e.g. 30m; needs session"`
	Format  string            `json:"format,omitempty" jsonschema:"markdown (default: HTML becomes Markdown) or raw"`
	Method  string            `json:"method,omitempty" jsonschema:"GET (default) or HEAD"`
	Headers map[string]string `json:"headers,omitempty" jsonschema:"extra request headers, e.g. Accept-Language"`
}

// Headers an agent may not set: they belong to the hop to Rota, not the site.
var droppedHeaders = map[string]bool{
	"Proxy-Authorization": true, "Proxy-Connection": true, "Connection": true, "Keep-Alive": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true, "Host": true, "Content-Length": true,
}

// proxyRefusal is the proxy port's own error, with its text for the agent.
func proxyRefusal(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	msg := strings.TrimSpace(string(b))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("rota proxy refused the request (%d): %s", resp.StatusCode, msg)
}

// fetch gets a.URL through the proxy at proxyURL and renders it for an agent:
// a "URL: <final> · <status> · <type>" line, then the body.
func fetch(ctx context.Context, proxyURL *url.URL, a fetchArgs) (string, error) {
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("url must be an absolute http or https URL")
	}
	if err := checkHost(u.Hostname()); err != nil {
		return "", err
	}
	method := strings.ToUpper(a.Method)
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodHead {
		return "", errors.New("method must be GET or HEAD")
	}
	if a.Format != "" && a.Format != "markdown" && a.Format != "raw" {
		return "", errors.New("format must be markdown or raw")
	}

	client := &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: fetchTLS,
			OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
				if resp.StatusCode != http.StatusOK {
					return proxyRefusal(resp)
				}
				return nil
			},
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > fetchRedirects {
				return fmt.Errorf("stopped after %d redirects", fetchRedirects)
			}
			return checkHost(r.URL.Hostname())
		},
	}
	defer client.CloseIdleConnections()

	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return "", err
	}
	for k, v := range a.Headers {
		if !droppedHeaders[http.CanonicalHeaderKey(k)] {
			req.Header.Set(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop "Get <url>:" noise; the agent knows the URL
		}
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && strings.HasPrefix(resp.Header.Get("Proxy-Status"), "rota") {
		return "", proxyRefusal(resp)
	}

	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	head := fmt.Sprintf("URL: %s · %d · %s", resp.Request.URL, resp.StatusCode, ctype)
	if method == http.MethodHead {
		return head, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, fetchMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("reading the response: %w", err)
	}
	truncated := len(body) > fetchMaxBytes
	if truncated {
		body = body[:fetchMaxBytes]
	}

	var text string
	switch {
	case !isText(ctype):
		return head + "\nbinary content, " + strconv.Itoa(len(body)) + " bytes", nil
	case a.Format != "raw" && (ctype == "text/html" || ctype == "application/xhtml+xml"):
		md, err := htmltomarkdown.ConvertString(string(body))
		if err != nil {
			return "", fmt.Errorf("converting HTML to Markdown: %w (try format raw)", err)
		}
		text = md
	default:
		text = string(body)
	}
	if truncated {
		text += "\n[truncated at 5 MiB]"
	}
	return head + "\n" + text, nil
}

func isText(ctype string) bool {
	return ctype == "" || strings.HasPrefix(ctype, "text/") || ctype == "application/json" ||
		strings.HasSuffix(ctype, "+json") || strings.HasSuffix(ctype, "+xml") ||
		ctype == "application/xml" || ctype == "application/javascript"
}

func addFetchURL(s *sdk.Server, d Deps) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "fetch_url",
		Description: "Fetches a web page through Rota's rotating proxies and returns it as text: HTML becomes Markdown " +
			"(format raw keeps it as is), JSON and text come back unchanged. The first line gives the final URL, status and content type. " +
			"Optional targeting: country, city (needs country), session (sticky exit IP) and ttl (needs session). " +
			"GET or HEAD only; at most 30 seconds, 5 MiB and 5 redirects; private and local addresses are refused. Does not run JavaScript: use get_proxy with a browser for such pages.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, a fetchArgs) (*sdk.CallToolResult, any, error) {
		c, ok := CallerFrom(ctx)
		if !ok {
			return nil, nil, errors.New("not signed in")
		}
		seg, err := targetSegments(a.Country, a.City, a.Session, a.TTL)
		if err != nil {
			return nil, nil, err
		}
		start := time.Now()
		out, err := fetch(ctx, proxyURL(c, seg, "127.0.0.1:"+strconv.Itoa(d.ProxyPort)), a)
		status := "error"
		if err == nil {
			status = strings.SplitN(strings.SplitN(out, "\n", 2)[0], " · ", 3)[1]
		}
		if d.Logger != nil {
			d.Logger.Info("mcp tool call", "tool", "fetch_url", "user", c.Username,
				"target", strings.TrimPrefix(seg, "-"), "status", status, "duration_ms", time.Since(start).Milliseconds())
		}
		if err != nil {
			return nil, nil, err
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: out}}}, nil, nil
	})
}
