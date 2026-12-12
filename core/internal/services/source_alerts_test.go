package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/database/dbtest"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

func TestSourceAlertsFire(t *testing.T) {
	ctx := context.Background()
	db := database.NewFromPool(dbtest.Pool(t), logger.New("error"))
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = append(got, body)
		mu.Unlock()
	}))
	defer hook.Close()
	fired := func() []map[string]any { mu.Lock(); defer mu.Unlock(); return append([]map[string]any(nil), got...) }

	repo := repository.NewSourceRepository(db)
	src, err := repo.Create(ctx, models.CreateProxySourceRequest{Name: "Residential", Protocol: "http", Provider: "zz-bal", ProviderConfig: json.RawMessage(`{}`), Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	rule := func(key string, below int64) {
		if _, err := repo.UpsertAlertRule(ctx, src.ID, key, models.UpsertSourceAlertRuleRequest{Enabled: true, Below: below, WebhookURL: hook.URL, CooldownMinutes: 60}); err != nil {
			t.Fatal(err)
		}
	}
	rule("credit", 1000)
	rule("isp_expiry", 7)
	rule("gone", 5)

	credit, soon := int64(850), time.Now().Add(72*time.Hour)
	src.Balance = []providers.Meter{
		{Key: "credit", Label: "Credit", Kind: providers.MeterMoney, Value: &credit},
		{Key: "isp_expiry", Label: "ISP plan", Kind: providers.MeterDate, Date: &soon},
	}
	alerts := NewSourceAlerts(repo, logger.New("error"))
	alerts.Check(ctx, *src)

	if f := fired(); len(f) != 2 {
		t.Fatalf("want credit and isp_expiry alerts, got %v", f)
	}
	first := fired()[0]
	meter, _ := first["meter"].(map[string]any)
	if first["event"] != "source.low_balance" || first["source_name"] != "Residential" || first["provider"] != "zz-bal" ||
		first["below"] != float64(1000) || meter["key"] != "credit" || meter["value"] != float64(850) || first["fired_at"] == nil {
		t.Errorf("payload %v", first)
	}

	alerts.Check(ctx, *src)
	if n := len(fired()); n != 2 {
		t.Errorf("cooldown ignored: %d webhooks", n)
	}

	later := time.Now().Add(10 * 24 * time.Hour)
	src.Balance[1].Date = &later
	if _, err := db.Pool.Exec(ctx, `UPDATE source_alert_rules SET last_fired_at = NULL`); err != nil {
		t.Fatal(err)
	}
	enough := int64(5000)
	src.Balance[0].Value = &enough
	alerts.Check(ctx, *src)
	if n := len(fired()); n != 2 {
		t.Errorf("nothing is low any more, yet %d webhooks", n)
	}
}
