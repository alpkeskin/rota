package services

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
	"github.com/alpkeskin/rota/core/internal/repository"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// SourceAlerts fires low-balance webhooks; Check runs after each successful
// balance refresh.
type SourceAlerts struct {
	repo   *repository.SourceRepository
	client *http.Client
	log    *logger.Logger
}

func NewSourceAlerts(repo *repository.SourceRepository, log *logger.Logger) *SourceAlerts {
	return &SourceAlerts{repo: repo, client: &http.Client{Timeout: 10 * time.Second}, log: log}
}

// sourceAlertPayload is the generic webhook body.
type sourceAlertPayload struct {
	Event      string          `json:"event"`
	SourceID   int             `json:"source_id"`
	SourceName string          `json:"source_name"`
	Provider   string          `json:"provider"`
	Meter      providers.Meter `json:"meter"`
	Below      int64           `json:"below"`
	FiredAt    time.Time       `json:"fired_at"`
}

// Check fires every enabled rule of src whose meter is below its threshold
// and whose cooldown has passed. A rule whose meter is missing does nothing.
func (s *SourceAlerts) Check(ctx context.Context, src models.ProxySource) {
	rules, err := s.repo.ListAlertRules(ctx, src.ID)
	if err != nil {
		s.log.Warn("source alerts: load rules failed", "source_id", src.ID, "error", err)
		return
	}
	now := time.Now().UTC()
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if rule.LastFiredAt != nil && now.Sub(*rule.LastFiredAt) < time.Duration(rule.CooldownMinutes)*time.Minute {
			continue
		}
		m, ok := findMeter(src.Balance, rule.MeterKey)
		if !ok || !isLow(m, rule.Below, now) {
			continue
		}
		payload := sourceAlertPayload{Event: "source.low_balance", SourceID: src.ID, SourceName: src.Name,
			Provider: src.Provider, Meter: m, Below: rule.Below, FiredAt: now}
		text := fmt.Sprintf("🔴 Rota low balance\nSource: %s (#%d)\n%s: %s\nAlert below: %s",
			src.Name, src.ID, m.Label, meterText(m, now), thresholdText(m, rule.Below))
		if err := sendWebhook(ctx, s.client, rule.WebhookMethod, rule.WebhookURL, payload, text); err != nil {
			s.log.Error("source alert webhook failed", "rule_id", rule.ID, "url", redactWebhookURL(rule.WebhookURL), "error", err)
			continue
		}
		if err := s.repo.MarkAlertFired(ctx, rule.ID, now); err != nil {
			s.log.Warn("source alerts: mark fired failed", "rule_id", rule.ID, "error", err)
		}
	}
}

func findMeter(ms []providers.Meter, key string) (providers.Meter, bool) {
	for _, m := range ms {
		if m.Key == key {
			return m, true
		}
	}
	return providers.Meter{}, false
}

// isLow: date meters compare days left; others compare the value.
func isLow(m providers.Meter, below int64, now time.Time) bool {
	if m.Kind == providers.MeterDate {
		return m.Date != nil && m.Date.Sub(now) < time.Duration(below)*24*time.Hour
	}
	return m.Value != nil && *m.Value < below
}

func meterText(m providers.Meter, now time.Time) string {
	switch {
	case m.Kind == providers.MeterDate && m.Date != nil:
		return fmt.Sprintf("expires %s (%d days)", m.Date.Format("2 Jan 2006"), int(m.Date.Sub(now).Hours()/24))
	case m.Value != nil:
		return thresholdText(m, *m.Value)
	}
	return "unknown"
}

func thresholdText(m providers.Meter, v int64) string {
	switch m.Kind {
	case providers.MeterDate:
		return fmt.Sprintf("%d days left", v)
	case providers.MeterMoney:
		return fmt.Sprintf("%.2f %s", float64(v)/100, m.Currency)
	case providers.MeterBytes:
		return fmt.Sprintf("%.2f GB", float64(v)/1e9)
	}
	return fmt.Sprintf("%d", v)
}
