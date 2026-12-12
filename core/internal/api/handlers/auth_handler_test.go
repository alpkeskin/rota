package handlers

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// TestAdminInfoReportsEnvManaged: while ROTA_ADMIN_PASSWORD is set, dashboard
// credential changes revert on restart, so the UI must be told.
func TestAdminInfoReportsEnvManaged(t *testing.T) {
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	admin := repository.NewAdminRepository(db)
	if _, err := admin.Seed(context.Background(), "admin", "pass-123"); err != nil {
		t.Fatal(err)
	}
	for _, managed := range []bool{true, false} {
		h := NewAuthHandler(nil, admin, logger.New("error"), "secret", managed)
		rec := httptest.NewRecorder()
		h.GetAdminInfo(rec, httptest.NewRequest("GET", "/api/v1/auth/me", nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["username"] != "admin" || body["env_managed"] != managed {
			t.Fatalf("managed=%v: body %v", managed, body)
		}
	}
}
