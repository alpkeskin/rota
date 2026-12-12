package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestHealthReportsTimescale(t *testing.T) {
	h := NewHealthHandler(database.NewFromPool(nil, logger.New("error")), nil, logger.New("error"))
	rec := httptest.NewRecorder()
	h.Health(rec, httptest.NewRequest("GET", "/health", nil))

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["timescale"].(bool); !ok || v {
		t.Fatalf("timescale = %#v, want false for a DB without the extension", body["timescale"])
	}
}
