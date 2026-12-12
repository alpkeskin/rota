package proxy

import (
	"context"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// TestUserAuthCacheHitIsCheap: after the first login, requests must not pay a
// bcrypt comparison each (~50ms of CPU), yet a wrong password is still refused
// and an invalidated user is checked against the database again.
func TestUserAuthCacheHitIsCheap(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepository(db)
	u, err := users.Create(ctx, models.CreateProxyUserRequest{Username: "carol", Password: "secret-1", Enabled: true, MaxRetries: 3})
	if err != nil {
		t.Fatal(err)
	}
	m := NewUserAuthMiddleware(users, repository.NewPoolRepository(db), db, nil, &models.RotationSettings{}, logger.New("error"))

	if _, err := m.resolve(ctx, "carol", "secret-1"); err != nil {
		t.Fatalf("first login: %v", err)
	}
	start := time.Now()
	for range 30 {
		if _, err := m.resolve(ctx, "carol", "secret-1"); err != nil {
			t.Fatalf("cached login: %v", err)
		}
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("30 cached logins took %v; bcrypt is still on the hot path", d)
	}
	if _, err := m.resolve(ctx, "carol", "wrong"); err == nil {
		t.Fatal("wrong password accepted from cache")
	}

	disabled := false
	if _, err := users.Update(ctx, u.ID, models.UpdateProxyUserRequest{Enabled: &disabled, MaxRetries: 3}); err != nil {
		t.Fatal(err)
	}
	m.InvalidateUser("carol")
	if _, err := m.resolve(ctx, "carol", "secret-1"); err == nil {
		t.Fatal("disabled user accepted after invalidation")
	}
}
