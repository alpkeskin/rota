package mcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// fakeProxy is a forward proxy for plain HTTP and CONNECT that records the
// Proxy-Authorization it saw and can refuse with a fixed status and body.
type fakeProxy struct {
	*httptest.Server
	mu      sync.Mutex
	auths   []string
	headers []http.Header
	status  int // non-zero: refuse every request with it
	body    string
}

func newFakeProxy(t *testing.T) *fakeProxy {
	p := &fakeProxy{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.auths = append(p.auths, r.Header.Get("Proxy-Authorization"))
		p.headers = append(p.headers, r.Header.Clone())
		status, body := p.status, p.body
		p.mu.Unlock()
		if status != 0 {
			w.Header().Set("Proxy-Status", "rota")
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
		if r.Method == http.MethodConnect {
			up, err := net.Dial("tcp", r.Host)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusOK)
			conn, buf, _ := w.(http.Hijacker).Hijack()
			go func() { io.Copy(up, buf); up.Close() }()
			io.Copy(conn, up)
			conn.Close()
			return
		}
		r.RequestURI = ""
		r.Header.Del("Proxy-Authorization")
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProxy) url(user, pass string) *url.URL {
	u, _ := url.Parse(p.URL)
	u.User = url.UserPassword(user, pass)
	return u
}

func (p *fakeProxy) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.auths...)
}

// The test sites run on loopback, which fetch refuses.
func TestMain(m *testing.M) {
	checkHost = func(string) error { return nil }
	os.Exit(m.Run())
}

// tlsSite serves h over TLS and makes fetch trust it for the test.
func tlsSite(t *testing.T, h http.HandlerFunc) *httptest.Server {
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	old := fetchTLS
	fetchTLS = srv.Client().Transport.(*http.Transport).TLSClientConfig
	t.Cleanup(func() { fetchTLS = old })
	return srv
}

func plainSite(t *testing.T, h http.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func serve(ctype, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ctype)
		io.WriteString(w, body)
	}
}

func TestFetchMarkdown(t *testing.T) {
	p := newFakeProxy(t)
	site := tlsSite(t, serve("text/html; charset=utf-8", `<html><head><script>x()</script></head><body><h1>Hi</h1><a href="/a">A</a></body></html>`))
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	first, body, _ := strings.Cut(out, "\n")
	if first != "URL: "+site.URL+" · 200 · text/html" {
		t.Errorf("first line %q", first)
	}
	if !strings.Contains(body, "# Hi") || !strings.Contains(body, "[A](") || strings.Contains(body, "x()") {
		t.Errorf("markdown body %q", body)
	}
}

func TestFetchRawAndJSON(t *testing.T) {
	p := newFakeProxy(t)
	html := `<p>raw <b>x</b></p>`
	site := plainSite(t, serve("text/html", html))
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL, Format: "raw"})
	if err != nil || !strings.HasSuffix(out, "\n"+html) {
		t.Errorf("raw: %q %v", out, err)
	}
	js := `{"a":[1,2]}`
	site2 := plainSite(t, serve("application/json", js))
	out, err = fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site2.URL})
	if err != nil || !strings.HasSuffix(out, "\n"+js) {
		t.Errorf("json: %q %v", out, err)
	}
}

func TestFetchBinary(t *testing.T) {
	p := newFakeProxy(t)
	site := plainSite(t, serve("image/png", "0123456789"))
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL})
	if err != nil || !strings.Contains(out, "· image/png\n") || !strings.HasSuffix(out, "binary content, 10 bytes") {
		t.Errorf("binary: %q %v", out, err)
	}
}

func TestFetchTruncates(t *testing.T) {
	p := newFakeProxy(t)
	site := plainSite(t, serve("text/plain", strings.Repeat("a", 6<<20)))
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(out, "\n")
	kept, ok := strings.CutSuffix(body, "\n[truncated at 5 MiB]")
	if !ok || len(kept) != 5<<20 {
		t.Errorf("body length %d, suffix %q", len(body), body[len(body)-30:])
	}
}

func TestFetchRedirects(t *testing.T) {
	p := newFakeProxy(t)
	var site *httptest.Server
	site = plainSite(t, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if n > 0 {
			http.Redirect(w, r, "/"+strconv.Itoa(n-1), http.StatusFound)
			return
		}
		io.WriteString(w, "done")
	})
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL + "/2"})
	if err != nil || !strings.HasPrefix(out, "URL: "+site.URL+"/0 · 200") {
		t.Errorf("2 redirects: %q %v", out, err)
	}
	if _, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL + "/6"}); err == nil || !strings.Contains(err.Error(), "5 redirects") {
		t.Errorf("6 redirects: %v", err)
	}
}

func TestFetchNon2xx(t *testing.T) {
	p := newFakeProxy(t)
	site := plainSite(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	out, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL})
	if err != nil || !strings.Contains(strings.SplitN(out, "\n", 2)[0], "· 404 ·") {
		t.Errorf("404: %q %v", out, err)
	}
}

func TestFetchCredentialsAndTarget(t *testing.T) {
	p := newFakeProxy(t)
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice-country-us:p@ss:%1"))
	httpSite := plainSite(t, serve("text/plain", "ok"))
	httpsSite := tlsSite(t, serve("text/plain", "ok"))
	u := p.url("alice-country-us", "p@ss:%1")
	for _, s := range []string{httpSite.URL, httpsSite.URL} {
		if _, err := fetch(context.Background(), u, fetchArgs{URL: s}); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := p.seen(); len(got) != 2 || got[0] != want || got[1] != want {
		t.Errorf("proxy saw %q, want %q twice", got, want)
	}
}

func TestFetchProxyErrorText(t *testing.T) {
	p := newFakeProxy(t)
	p.status, p.body = http.StatusBadGateway, "no proxy in your pools supports: city\n"
	site := tlsSite(t, serve("text/plain", "ok"))
	if _, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL}); err == nil || !strings.Contains(err.Error(), "no proxy in your pools supports: city") {
		t.Errorf("CONNECT refusal: %v", err)
	}
	p.status, p.body = http.StatusBadRequest, `invalid country: "usa" is not a two-letter country code`+"\n"
	plain := plainSite(t, serve("text/plain", "ok"))
	if _, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: plain.URL}); err == nil || !strings.Contains(err.Error(), `invalid country: "usa"`) {
		t.Errorf("HTTP refusal: %v", err)
	}
}

func TestFetchRejects(t *testing.T) {
	p := newFakeProxy(t)
	for _, a := range []fetchArgs{{URL: "ftp://x"}, {URL: ""}, {URL: "http://x", Method: "POST"}} {
		if _, err := fetch(context.Background(), p.url("u", "p"), a); err == nil {
			t.Errorf("%+v accepted", a)
		}
	}
	site := plainSite(t, serve("text/plain", "ok"))
	_, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: site.URL, Headers: map[string]string{
		"Proxy-Authorization": "Basic evil", "Connection": "close", "X-Test": "yes",
	}})
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	h := p.headers[len(p.headers)-1]
	p.mu.Unlock()
	if h.Get("X-Test") != "yes" || strings.Contains(h.Get("Proxy-Authorization"), "evil") || h.Get("Connection") == "close" {
		t.Errorf("forwarded headers %v", h)
	}
}

func TestPublicHost(t *testing.T) {
	for _, h := range []string{
		"localhost", "LOCALHOST.", "app.localhost", "127.0.0.1", "127.8.8.8", "::1", "::ffff:127.0.0.1",
		"10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "fe80::1", "fe80::1%eth0", "fd00:ec2::254",
		"100.64.0.1", "0.0.0.0", "::", "224.0.0.1", "ff02::1",
		// other spellings of 127.0.0.1 that resolvers accept
		"127.1", "2130706433", "0x7f000001", "0177.0.0.1", "0x7f.1", "127.0.0.1.",
	} {
		if publicHost(h) == nil {
			t.Errorf("%q allowed", h)
		}
	}
	for _, h := range []string{"example.com", "example.com.", "8.8.8.8", "172.32.0.1", "100.128.0.1", "2606:4700::1111", "1.example.com", "localhost.example.com", "xn--bcher-kva.example"} {
		if err := publicHost(h); err != nil {
			t.Errorf("%q refused: %v", h, err)
		}
	}
}

// A private address must be refused before anything reaches the proxy, both as
// the URL and as the target of a redirect.
func TestFetchRefusesPrivateHosts(t *testing.T) {
	p := newFakeProxy(t)
	if err := fetchWith(t, publicHost, p, "http://169.254.169.254/latest/meta-data/"); err == nil || !strings.Contains(err.Error(), "169.254.169.254") {
		t.Errorf("direct: %v", err)
	}
	if n := len(p.seen()); n != 0 {
		t.Errorf("direct: %d requests reached the proxy", n)
	}

	site := plainSite(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	})
	siteHost := site.Listener.Addr().(*net.TCPAddr).IP.String()
	allowSite := func(h string) error {
		if h == siteHost {
			return nil
		}
		return publicHost(h)
	}
	if err := fetchWith(t, allowSite, p, site.URL); err == nil || !strings.Contains(err.Error(), "169.254.169.254") {
		t.Errorf("redirect: %v", err)
	}
	if n := len(p.seen()); n != 1 {
		t.Errorf("redirect: %d requests reached the proxy, want only the first", n)
	}
}

func fetchWith(t *testing.T, check func(string) error, p *fakeProxy, target string) error {
	t.Helper()
	old := checkHost
	checkHost = check
	defer func() { checkHost = old }()
	_, err := fetch(context.Background(), p.url("u", "p"), fetchArgs{URL: target})
	return err
}

func TestFetchToolLogs(t *testing.T) {
	p := newFakeProxy(t)
	site := plainSite(t, serve("text/plain", "secret-body-text"))
	log := logger.New("info")
	var mu sync.Mutex
	var lines []string
	log.AddHook(func(_, msg string, attrs map[string]any) {
		mu.Lock()
		lines = append(lines, fmt.Sprint(msg, attrs))
		mu.Unlock()
	})
	srv := httptest.NewServer(NewHandler(Deps{
		Users: &fakeUsers{users: map[string]models.ProxyUser{
			"alice:p@ss:1": {ID: 1, Username: "alice", Enabled: true, AllowMCP: true},
		}},
		ClientIP:  func(*http.Request) string { return "203.0.113.9" },
		ProxyPort: p.Server.Listener.Addr().(*net.TCPAddr).Port,
		Logger:    log,
	}))
	t.Cleanup(srv.Close)
	cs := connect(t, srv.URL, "alice", "p@ss:1")
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "fetch_url", Arguments: map[string]any{"url": site.URL, "country": "us"}})
	if err != nil || res.IsError {
		t.Fatalf("fetch_url: %+v %v", res, err)
	}
	if text := res.Content[0].(*sdk.TextContent).Text; !strings.Contains(text, "secret-body-text") {
		t.Errorf("tool text %q", text)
	}
	if got := p.seen(); len(got) != 1 || got[0] != "Basic "+base64.StdEncoding.EncodeToString([]byte("alice-country-us:p@ss:1")) {
		t.Errorf("proxy saw %q", got)
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	var found string
	for _, l := range lines {
		if strings.Contains(l, "fetch_url") {
			found = l
		}
	}
	for _, want := range []string{"alice", "country", "200"} {
		if !strings.Contains(found, want) {
			t.Errorf("log %q lacks %q", found, want)
		}
	}
	for _, bad := range []string{"p@ss", "secret-body-text"} {
		if strings.Contains(strings.Join(lines, "\n"), bad) {
			t.Errorf("logs contain %q", bad)
		}
	}
}
