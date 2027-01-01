package mcp

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// fakeUsers is an Authenticator over a fixed user table.
type fakeUsers struct {
	users map[string]models.ProxyUser // password is the key suffix after ":"
	calls atomic.Int32
}

func (f *fakeUsers) Authenticate(_ context.Context, username, password string) (*models.ProxyUser, error) {
	f.calls.Add(1)
	u, ok := f.users[username+":"+password]
	if !ok {
		return nil, repository.ErrBadCredentials
	}
	if !u.Enabled {
		return nil, repository.ErrBadCredentials
	}
	return &u, nil
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{users: map[string]models.ProxyUser{
		"alice:p@ss:1": {ID: 1, Username: "alice", Enabled: true, AllowMCP: true},
		"nomcp:pw":     {ID: 2, Username: "nomcp", Enabled: true},
		"disabled:pw":  {ID: 3, Username: "disabled", Enabled: false, AllowMCP: true},
	}}
}

type basicAuth struct{ user, pass string }

func (b basicAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.SetBasicAuth(b.user, b.pass)
	return http.DefaultTransport.RoundTrip(r)
}

func newTestHandler(t *testing.T, users Authenticator, allowIP func(string) bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(NewHandler(Deps{
		Users:     users,
		AllowIP:   allowIP,
		ClientIP:  func(r *http.Request) string { return "203.0.113.9" },
		ProxyPort: 8000,
		Logger:    logger.New("error"),
	}))
	t.Cleanup(srv.Close)
	return srv
}

func connect(t *testing.T, url, user, pass string) *sdk.ClientSession {
	t.Helper()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: basicAuth{user, pass}},
		MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatalf("connect as %s: %v", user, err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestMCPAuth(t *testing.T) {
	users := newFakeUsers()
	srv := newTestHandler(t, users, nil)

	var bodies []string
	for _, h := range []string{
		"",
		"Basic !!!",
		"Basic " + base64.StdEncoding.EncodeToString([]byte("alice:wrong")),
		"Basic " + base64.StdEncoding.EncodeToString([]byte("disabled:pw")),
		"Basic " + base64.StdEncoding.EncodeToString([]byte("nomcp:pw")),
	} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
		if h != "" {
			req.Header.Set("Authorization", h)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Basic realm="rota-mcp"` {
			t.Errorf("%q: %d %q", h, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
		bodies = append(bodies, string(b))
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Errorf("401 bodies differ: %q vs %q", b, bodies[0])
		}
	}

	before := users.calls.Load()
	cs := connect(t, srv.URL, "alice", "p@ss:1")
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	if strings.Join(names, ",") != "fetch_url,get_proxy" && strings.Join(names, ",") != "get_proxy,fetch_url" {
		t.Errorf("tools = %v", names)
	}
	connect(t, srv.URL, "alice", "p@ss:1")
	if n := users.calls.Load() - before; n != 1 {
		t.Errorf("Authenticate ran %d times for cached credentials, want 1", n)
	}
}

func TestMCPIPLimitBeforeAuth(t *testing.T) {
	users := newFakeUsers()
	srv := newTestHandler(t, users, func(ip string) bool { return ip != "203.0.113.9" })
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
	req.SetBasicAuth("alice", "p@ss:1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || users.calls.Load() != 0 {
		t.Errorf("status %d, auth calls %d; want 429 before auth", resp.StatusCode, users.calls.Load())
	}
}

func TestTargetSegments(t *testing.T) {
	for _, tc := range []struct{ country, city, session, ttl, want, errHas string }{
		{"us", "new_york", "abc", "30m", "-country-us-city-new_york-session-abc-ttl-30m", ""},
		{"US", "", "", "", "-country-us", ""},
		{"", "", "", "", "", ""},
		{"", "london", "", "", "", "city"},
		{"usa", "", "", "", "", "country"},
		{"", "", "", "30m", "", "ttl"},
		{"us", "x-session-y", "", "", "", "city"},
	} {
		got, err := targetSegments(tc.country, tc.city, tc.session, tc.ttl)
		if tc.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), tc.errHas) {
				t.Errorf("%+v: err %v, want one naming %s", tc, err, tc.errHas)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%+v: %q, %v", tc, got, err)
		}
	}
}

func TestProxyHostPort(t *testing.T) {
	for _, tc := range []struct{ host, public, want string }{
		{"rota.example.com", "proxy.example.com:9000", "proxy.example.com:9000"},
		{"rota.example.com", "", "rota.example.com:8000"},
		{"rota.example.com:443", "", "rota.example.com:8000"},
		{"[::1]:80", "", "[::1]:8000"},
		{"127.0.0.1", "", "127.0.0.1:8000"},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://x/mcp", nil)
		r.Host = tc.host
		if got := proxyHostPort(r, tc.public, 8000); got != tc.want {
			t.Errorf("host %q public %q: %q, want %q", tc.host, tc.public, got, tc.want)
		}
	}
}

func TestGetProxy(t *testing.T) {
	srv := newTestHandler(t, newFakeUsers(), nil)
	cs := connect(t, srv.URL, "alice", "p@ss:1")
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "get_proxy", Arguments: map[string]any{"country": "de", "session": "s1"}})
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(srv.URL, "http://")
	host = host[:strings.LastIndex(host, ":")]
	want := "http://alice-country-de-session-s1:p%40ss%3A1@" + host + ":8000"
	text := res.Content[0].(*sdk.TextContent).Text
	if res.IsError || !strings.Contains(text, want) {
		t.Fatalf("get_proxy: error=%v text=%s, want %s", res.IsError, text, want)
	}
	out, _ := res.StructuredContent.(map[string]any)
	if out["username"] != "alice-country-de-session-s1" || out["password"] != "p@ss:1" || out["server"] != "http://"+host+":8000" {
		t.Errorf("structured: %v", out)
	}
	bad, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "get_proxy", Arguments: map[string]any{"country": "usa"}})
	if err != nil || !bad.IsError || !strings.Contains(bad.Content[0].(*sdk.TextContent).Text, "country") {
		t.Errorf("bad country: %+v %v", bad, err)
	}
}

// Editing a user (MCP access off, new password, disabled) must apply at once,
// as it does on the proxy port: Forget drops the cached sign-in.
func TestMCPForgetDropsCachedSignIn(t *testing.T) {
	users := newFakeUsers()
	h := NewHandler(Deps{Users: users, ClientIP: func(*http.Request) string { return "203.0.113.9" }, ProxyPort: 8000, Logger: logger.New("error")})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	connect(t, srv.URL, "alice", "p@ss:1")

	u := users.users["alice:p@ss:1"]
	u.AllowMCP = false
	users.users["alice:p@ss:1"] = u
	h.Forget("alice")

	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
	req.SetBasicAuth("alice", "p@ss:1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("after Forget with MCP access off: %d, want 401", resp.StatusCode)
	}
}

// Behind a reverse proxy on the same host (Caddy on the host, tailscale serve)
// the connection is loopback but Host is the public name. /mcp always needs
// Basic auth, so the SDK's localhost guard must not answer 403 there.
func TestMCPBehindSameHostReverseProxy(t *testing.T) {
	srv := newTestHandler(t, newFakeUsers(), nil)
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
	req.Host = "rota.example.com"
	req.SetBasicAuth("alice", "p@ss:1")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("public Host on a loopback connection: %d %s, want 200", resp.StatusCode, b)
	}
}
