package services

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// fakeBalancer reports a fixed credit, or fails while failing is set.
type fakeBalancer struct{ failing atomic.Bool }

func (f *fakeBalancer) Info() providers.Info                                     { return providers.Info{ID: "zz-bal", Name: "zz-bal"} }
func (f *fakeBalancer) Validate(json.RawMessage) error                           { return nil }
func (f *fakeBalancer) Fetch(context.Context, json.RawMessage) ([]string, error) { return nil, nil }
func (f *fakeBalancer) Balance(context.Context, json.RawMessage) ([]providers.Meter, error) {
	if f.failing.Load() {
		return nil, errors.New("api down")
	}
	v := int64(850)
	return []providers.Meter{{Key: "credit", Label: "Credit", Kind: providers.MeterMoney, Value: &v}}, nil
}

var testBalancer = &fakeBalancer{}

func init() { providers.Register(testBalancer) }

func TestBalanceRefresh(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewSourceRepository(db)
	src, err := repo.Create(ctx, models.CreateProxySourceRequest{Name: "bal", Protocol: "http", Provider: "zz-bal", ProviderConfig: json.RawMessage(`{}`), Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.Create(ctx, models.CreateProxySourceRequest{Name: "list", URL: "http://example.test/l.txt", Protocol: "http", Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	svc := NewBalanceService(repo, func(context.Context, models.ProxySource) { calls.Add(1) }, logger.New("error"))

	got, err := svc.RefreshNow(ctx, src.ID)
	if err != nil || len(got.Balance) != 1 || *got.Balance[0].Value != 850 || got.BalanceError != nil || got.BalanceCheckedAt == nil {
		t.Fatalf("refresh = %+v, %v", got, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("onRefreshed called %d times", calls.Load())
	}

	testBalancer.failing.Store(true)
	defer testBalancer.failing.Store(false)
	got, err = svc.RefreshNow(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Balance) != 1 || got.BalanceError == nil || *got.BalanceError != "api down" {
		t.Fatalf("failed refresh must keep the last balance and set the error: %+v", got)
	}
	if calls.Load() != 1 {
		t.Error("a failed refresh must not run the alert check")
	}

	if _, err := svc.RefreshNow(ctx, list.ID); !errors.Is(err, ErrNoBalance) {
		t.Errorf("list source: %v, want ErrNoBalance", err)
	}
	if _, err := svc.RefreshNow(ctx, 99999); !errors.Is(err, ErrSourceNotFound) {
		t.Errorf("unknown source: %v, want ErrSourceNotFound", err)
	}

	testBalancer.failing.Store(false)
	svc.refreshAll(ctx)
	if calls.Load() != 2 {
		t.Errorf("refreshAll must refresh the balancer source only (calls %d)", calls.Load())
	}
}
