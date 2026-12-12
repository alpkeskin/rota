package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestBytefulBalance(t *testing.T) {
	var serviceQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/customer/retrieve":
			w.Write(mustRead(t, "testdata/byteful_customer.json"))
		case "/residential/summary":
			w.Write(mustRead(t, "testdata/byteful_residential_summary.json"))
		case "/service/search":
			serviceQuery = r.URL.RawQuery
			w.Write(mustRead(t, "testdata/byteful_services.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b := &byteful{baseURL: srv.URL + "/", client: srv.Client(), backoff: time.Millisecond}

	meters, err := b.Balance(context.Background(), json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["residential","isp"]}`))
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Meter{}
	for _, m := range meters {
		byKey[m.Key] = m
	}
	if len(meters) != 3 {
		t.Fatalf("meters %+v, want credit, residential_bytes, isp_expiry", meters)
	}
	if c := byKey["credit"]; c.Kind != MeterMoney || *c.Value != 1245 || c.Currency != "" {
		t.Errorf("credit %+v", c)
	}
	if r := byKey["residential_bytes"]; r.Kind != MeterBytes || *r.Value != 7003114 || *r.Limit != 10024144 {
		t.Errorf("residential %+v", r)
	}
	want := time.Date(2023, 10, 12, 10, 0, 0, 0, time.UTC)
	if d := byKey["isp_expiry"]; d.Kind != MeterDate || d.Date == nil || !d.Date.Equal(want) {
		t.Errorf("isp expiry %+v, want earliest %v", d, want)
	}
	if serviceQuery == "" {
		t.Error("service search not called")
	}
}

func TestBytefulExpiryTimes(t *testing.T) {
	for in, want := range map[string]time.Time{
		"2023-10-12 10:00:00":       time.Date(2023, 10, 12, 10, 0, 0, 0, time.UTC),
		"2023-10-12T10:00:00+02:00": time.Date(2023, 10, 12, 8, 0, 0, 0, time.UTC),
	} {
		got, err := parseBytefulTime(in)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseBytefulTime(%q) = %v, %v", in, got, err)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
