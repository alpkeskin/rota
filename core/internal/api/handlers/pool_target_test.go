package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestPoolDefaultTargetValidation(t *testing.T) {
	h := &PoolHandler{logger: logger.New("error")}
	for _, target := range []string{
		`{"sticky_minutes":1441}`,
		`{"sticky_minutes":-1}`,
		`{"country":"usa"}`,
		`{"city":"paris"}`,
		`{"country":"us","city":"new york"}`,
	} {
		rec := httptest.NewRecorder()
		body := `{"name":"p","rotation_method":"roundrobin","default_target":` + target + `}`
		h.Create(rec, httptest.NewRequest("POST", "/api/v1/pools", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("default_target %s: got %d, want 400", target, rec.Code)
		}
	}
}
