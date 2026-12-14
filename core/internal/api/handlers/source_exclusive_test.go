package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// zzClaimer claims whatever gateway key its config names.
type zzClaimer struct{}

func (zzClaimer) Info() providers.Info {
	return providers.Info{ID: "zz-claimer", Name: "ZZ", Website: "https://example.com"}
}
func (zzClaimer) Validate(json.RawMessage) error { return nil }
func (zzClaimer) Fetch(context.Context, json.RawMessage) ([]string, error) {
	return nil, nil
}
func (zzClaimer) ExclusiveKeys(cfg json.RawMessage) []string {
	var c struct{ Key string }
	_ = json.Unmarshal(cfg, &c)
	return []string{c.Key}
}

func init() { providers.Register(zzClaimer{}) }

// TestCheckExclusiveAcrossProviders: a gateway imported by one source can't be
// claimed by a second source, even of another provider.
func TestCheckExclusiveAcrossProviders(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewSourceRepository(db)
	owner, err := repo.Create(ctx, models.CreateProxySourceRequest{
		Name: "owner", Protocol: "http", Provider: "zz-claimer", Enabled: true, IntervalMinutes: 60,
		ProviderConfig: json.RawMessage(`{"key":"residential.byteful.com:8765|http"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &SourceHandler{sourceRepo: repo, logger: logger.New("error")}

	bytefulHTTP := json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["residential"]}`)
	err = h.checkExclusive(ctx, "byteful", bytefulHTTP, 0)
	if err == nil || !strings.Contains(err.Error(), "already imported by source") {
		t.Fatalf("byteful on a claimed gateway: err %v", err)
	}
	if err := h.checkExclusive(ctx, "zz-claimer", json.RawMessage(`{"key":"residential.byteful.com:8765|http"}`), owner.ID); err != nil {
		t.Fatalf("saving the owner again must pass: %v", err)
	}
	socks := json.RawMessage(`{"public_key":"a","private_key":"b","proxy_types":["residential"],"protocol":"socks5"}`)
	if err := h.checkExclusive(ctx, "byteful", socks, 0); err != nil {
		t.Fatalf("other protocol must pass: %v", err)
	}
}
