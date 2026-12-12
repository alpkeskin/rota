package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
	"github.com/golang-jwt/jwt/v5"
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
		h := NewAuthHandler(nil, admin, logger.New("error"), NewSigningKey("secret"), nil, managed)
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

// TestChangePasswordRevokesOldTokens: a password change is how an admin locks
// out someone holding a stolen token, so tokens issued before it must stop
// working while the session that made the change gets a fresh one.
func TestChangePasswordRevokesOldTokens(t *testing.T) {
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	admin := repository.NewAdminRepository(db)
	if _, err := admin.Seed(context.Background(), "admin", "pass-123"); err != nil {
		t.Fatal(err)
	}
	key := NewSigningKey("first-secret")
	h := NewAuthHandler(nil, admin, logger.New("error"), key, func(context.Context) (string, error) {
		return "second-secret", nil
	}, false)

	call := func(fn http.HandlerFunc, token, body string) map[string]any {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		fn(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != 200 {
			t.Fatalf("status %d: %v", rec.Code, out)
		}
		return out
	}
	old := call(h.Login, "", `{"username":"admin","password":"pass-123"}`)["token"].(string)
	fresh := call(h.ChangePassword, old, `{"current_password":"pass-123","new_password":"pass-456"}`)["token"].(string)

	valid := func(tok string) bool {
		_, err := jwt.Parse(tok, func(*jwt.Token) (any, error) { return key.Get(), nil })
		return err == nil
	}
	if valid(old) {
		t.Fatal("token issued before the password change still verifies")
	}
	if !valid(fresh) {
		t.Fatal("token returned by the password change does not verify")
	}
}
