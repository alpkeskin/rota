package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/internal/services"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/go-chi/chi/v5"
)

func TestRefreshBalanceStatuses(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewSourceRepository(db)
	list, err := repo.Create(ctx, models.CreateProxySourceRequest{Name: "list", URL: "http://example.test/l.txt", Protocol: "http", Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	h := NewSourceHandler(repo, nil, logger.New("error"))
	h.SetBalanceService(services.NewBalanceService(repo, nil, logger.New("error")))
	r := chi.NewRouter()
	r.Post("/sources/{id}/balance/refresh", h.RefreshBalance)
	for id, want := range map[string]int{"99999": http.StatusNotFound, "x": http.StatusBadRequest, strconv.Itoa(list.ID): http.StatusBadRequest} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("POST", "/sources/"+id+"/balance/refresh", nil))
		if rec.Code != want {
			t.Errorf("source %s: got %d, want %d", id, rec.Code, want)
		}
	}
}
