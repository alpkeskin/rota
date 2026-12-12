package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

func TestProviderList(t *testing.T) {
	rec := httptest.NewRecorder()
	NewProviderHandler(logger.New("error")).List(rec, httptest.NewRequest("GET", "/api/v1/providers", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Providers []struct {
			ID     string            `json:"id"`
			Fields []json.RawMessage `json:"fields"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Providers) == 0 || body.Providers[0].ID != "byteful" || len(body.Providers[0].Fields) != 5 {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func logoRequest(id string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	req := httptest.NewRequest("GET", "/api/v1/providers/"+id+"/logo", nil)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func TestProviderLogo(t *testing.T) {
	h := NewProviderHandler(logger.New("error"))

	rec := httptest.NewRecorder()
	h.Logo(rec, logoRequest("byteful"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("Content-Type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Errorf("Cache-Control %q", cc)
	}
	if !strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "<svg") {
		t.Errorf("body is not an SVG: %.40q", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.Logo(rec, logoRequest("nope"))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown id: status %d, want 404", rec.Code)
	}
}

func TestProviderPreview(t *testing.T) {
	h := NewProviderHandler(logger.New("error"))
	r := chi.NewRouter()
	r.Post("/providers/{id}/preview", h.Preview)
	post := func(id, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/providers/"+id+"/preview", strings.NewReader(body)))
		return rec
	}

	cfg := `{"address":"gate.example.com:7000","protocol":"http","username":"user","password":"s3cret",
	  "username_template":"{username}[-country-{country}][-session-{session}]",
	  "password_template":"{password}[_lifetime-{ttl_minutes}m]"}`
	rec := post("gateway", `{"config":`+cfg+`,"target":"country-us-session-abc123-ttl-30m"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "s3cret") {
		t.Fatalf("preview leaked the stored password: %s", rec.Body)
	}
	var got struct{ Address, Username, Password string }
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Username != "user-country-us-session-abc123" || got.Password != "********_lifetime-30m" || got.Address != "gate.example.com:7000" {
		t.Errorf("preview = %+v", got)
	}

	if rec := post("gateway", `{"config":`+cfg+`,"target":"country-zz9"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad target: got %d, want 400", rec.Code)
	}
	if rec := post("byteful", `{"config":{},"target":"country-us"}`); rec.Code != http.StatusNotFound {
		t.Errorf("non-previewer: got %d, want 404", rec.Code)
	}
}
