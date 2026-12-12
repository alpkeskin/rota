package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

func TestSourceAlertRuleEndpoints(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewSourceRepository(db)
	src, err := repo.Create(ctx, models.CreateProxySourceRequest{Name: "s", URL: "http://example.test/l.txt", Protocol: "http", Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	h := NewSourceHandler(repo, nil, logger.New("error"))
	r := chi.NewRouter()
	r.Get("/sources/{id}/alert-rules", h.ListAlertRules)
	r.Put("/sources/{id}/alert-rules/{meter_key}", h.PutAlertRule)
	r.Delete("/sources/{id}/alert-rules/{meter_key}", h.DeleteAlertRule)
	base := "/sources/" + strconv.Itoa(src.ID) + "/alert-rules"
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}

	for _, bad := range []string{
		`{"below":-1,"webhook_url":"https://h.example.com"}`,
		`{"below":10,"webhook_url":"ftp://h.example.com"}`,
		`{"below":10,"webhook_url":"not a url"}`,
		`{"below":10,"webhook_url":"https://h.example.com","webhook_method":"DELETE"}`,
	} {
		if rec := do("PUT", base+"/credit", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s: got %d, want 400", bad, rec.Code)
		}
	}
	rec := do("PUT", base+"/credit", `{"enabled":true,"below":1000,"webhook_url":"https://h.example.com/x"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"webhook_method":"POST"`) || !strings.Contains(rec.Body.String(), `"cooldown_minutes":60`) {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", base, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"meter_key":"credit"`) {
		t.Errorf("GET: %d %s", rec.Code, rec.Body)
	}
	if rec := do("DELETE", base+"/credit", ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE: %d", rec.Code)
	}
	if rec := do("DELETE", base+"/credit", ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE missing: %d, want 404", rec.Code)
	}
	if rec := do("GET", "/sources/99999/alert-rules", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown source: %d, want 404", rec.Code)
	}
}
