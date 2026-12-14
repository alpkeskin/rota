package repository

import (
	"context"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestPoolDefaultTargetRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := NewPoolRepository(db)
	want := models.PoolTarget{Country: "us", StickyMinutes: 30}
	p, err := repo.Create(ctx, models.CreatePoolRequest{Name: "res", RotationMethod: "roundrobin", StickCount: 1, DefaultTarget: &want})
	if err != nil {
		t.Fatal(err)
	}
	if p.DefaultTarget == nil || *p.DefaultTarget != want {
		t.Fatalf("create returned %+v", p.DefaultTarget)
	}
	got, _ := repo.GetByID(ctx, p.ID)
	if got.DefaultTarget == nil || *got.DefaultTarget != want {
		t.Fatalf("read back %+v", got.DefaultTarget)
	}
	upd, err := repo.Update(ctx, p.ID, models.UpdatePoolRequest{DefaultTarget: nil})
	if err != nil || upd.DefaultTarget != nil {
		t.Fatalf("update to nil: %+v, %v", upd, err)
	}
}
