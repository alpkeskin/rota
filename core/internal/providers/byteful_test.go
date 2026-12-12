package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestBytefulFetch(t *testing.T) {
	calls429 := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Public-Key") != "pub" || r.Header.Get("X-API-Private-Key") != "priv" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"Unauthorized","message":"API key authentication is required."}`)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/proxy/list_by_search":
			if q.Get("list_protocol") != "socks5" || q.Get("list_format") != "socks5" {
				t.Errorf("unexpected list query: %s", r.URL.RawQuery)
			}
			if calls429 == 0 {
				calls429++
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			page, _ := strconv.Atoi(q.Get("page"))
			n := bytefulPerPage
			if page == 2 {
				n = 3 // short page ends paging
			}
			data := make([]string, n)
			for i := range data {
				data[i] = fmt.Sprintf("socks5://u:p@10.0.%d.%d:6001", page, i)
			}
			json.NewEncoder(w).Encode(map[string]any{"data": data})
		case "/residential/list":
			if q.Get("list_session_type") != "rotating" || q.Get("country_id") != "gb" {
				t.Errorf("unexpected residential query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"data":["socks5://user_c_gb:pw@residential.byteful.com:8000"]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	b := &byteful{baseURL: srv.URL + "/", client: srv.Client(), backoff: time.Millisecond}

	cfg := json.RawMessage(`{"public_key":"pub","private_key":"priv","proxy_types":["isp","residential"],"protocol":"socks5","country":"gb"}`)
	lines, err := b.Fetch(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := bytefulPerPage + 3 + 1; len(lines) != want {
		t.Fatalf("got %d lines, want %d", len(lines), want)
	}
	if lines[len(lines)-1] != "socks5://user_c_gb:pw@residential.byteful.com:8000" {
		t.Errorf("last line = %q", lines[len(lines)-1])
	}

	_, err = b.Fetch(context.Background(), json.RawMessage(`{"public_key":"x","private_key":"y","proxy_types":["isp"],"protocol":"socks5"}`))
	if err == nil || err.Error() != "byteful isp: HTTP 401: API key authentication is required." {
		t.Errorf("auth error = %v", err)
	}
}

func TestBytefulBadResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>maintenance</html>")
	}))
	defer srv.Close()
	b := &byteful{baseURL: srv.URL + "/", client: srv.Client(), backoff: time.Millisecond}
	_, err := b.Fetch(context.Background(), json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["isp"]}`))
	if err == nil {
		t.Fatal("HTML 200 reply must be an error, got nil")
	}
}

func TestBytefulExclusiveKeys(t *testing.T) {
	b := &byteful{}
	for cfg, want := range map[string][]string{
		`{"public_key":"a","private_key":"b","proxy_types":["isp"]}`:                             nil,
		`{"public_key":"a","private_key":"b","proxy_types":["isp","residential"]}`:               {"residential.byteful.com:8765|http"},
		`{"public_key":"a","private_key":"b","proxy_types":["residential"],"protocol":"socks5"}`: {"residential.byteful.com:8765|socks5"},
		`{"public_key":"a","private_key":"b","proxy_types":["residential"],"country":"gb"}`:      {"residential.byteful.com:8765|http"},
	} {
		if got := b.ExclusiveKeys(json.RawMessage(cfg)); !slices.Equal(got, want) {
			t.Errorf("ExclusiveKeys(%s) = %q, want %q", cfg, got, want)
		}
	}
}

func TestBytefulValidate(t *testing.T) {
	b := &byteful{}
	for cfg, ok := range map[string]bool{
		`{"public_key":"a","private_key":"b","proxy_types":["isp"]}`:                    true,
		`{"public_key":"a","private_key":"b","proxy_types":[]}`:                         false,
		`{"public_key":"a","proxy_types":["isp"]}`:                                      false,
		`{"public_key":"a","private_key":"b","proxy_types":["mobile"]}`:                 false,
		`{"public_key":"a","private_key":"b","proxy_types":["isp"],"country":"gbr"}`:    false,
		`{"public_key":"a","private_key":"b","proxy_types":["isp"],"protocol":"https"}`: false,
	} {
		if err := b.Validate(json.RawMessage(cfg)); (err == nil) != ok {
			t.Errorf("Validate(%s) err=%v, want ok=%v", cfg, err, ok)
		}
	}
}

func TestRedactAndMergeSecrets(t *testing.T) {
	stored := json.RawMessage(`{"public_key":"pub","private_key":"priv","proxy_types":["isp"]}`)

	var red map[string]any
	json.Unmarshal(Redact("byteful", stored), &red)
	if red["public_key"] != secretMask || red["private_key"] != secretMask {
		t.Fatalf("not redacted: %v", red)
	}

	// Dashboard sends the masked/empty keys back with a changed type list.
	merged, err := MergeSecrets("byteful", stored, json.RawMessage(`{"public_key":"********","private_key":"","proxy_types":["datacenter"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var m bytefulConfig
	json.Unmarshal(merged, &m)
	if m.PublicKey != "pub" || m.PrivateKey != "priv" || m.ProxyTypes[0] != "datacenter" {
		t.Errorf("merge = %+v", m)
	}
}
