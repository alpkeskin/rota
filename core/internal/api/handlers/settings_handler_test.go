package handlers

import (
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
)

// TestValidateSettingsLogRetention: retention_days 0 would purge every log row
// and a 0h cleanup interval panics the ticker, so both are refused.
func TestValidateSettingsLogRetention(t *testing.T) {
	valid := func() models.Settings {
		var s models.Settings
		s.Rotation.Timeout = 90
		s.HealthCheck.Timeout = 60
		s.HealthCheck.Workers = 20
		s.LogRetention = models.LogRetentionSettings{RetentionDays: 7, CompressionAfterDays: 1, CleanupIntervalHours: 24}
		return s
	}
	h := &SettingsHandler{}
	base := valid()
	if err := h.validateSettings(&base); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	for name, mutate := range map[string]func(*models.Settings){
		"retention 0":    func(s *models.Settings) { s.LogRetention.RetentionDays = 0 },
		"retention -1":   func(s *models.Settings) { s.LogRetention.RetentionDays = -1 },
		"interval 0":     func(s *models.Settings) { s.LogRetention.CleanupIntervalHours = 0 },
		"compression -1": func(s *models.Settings) { s.LogRetention.CompressionAfterDays = -1 },
	} {
		s := valid()
		mutate(&s)
		if err := h.validateSettings(&s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
