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
		s.GlobalHealthCheck.IntervalMinutes = 30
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

// validBaseSettings returns a settings payload that passes all other
// validations, so only the global health check interval is under test.
func validBaseSettings(intervalMinutes int) *models.Settings {
	return &models.Settings{
		Rotation: models.RotationSettings{
			Timeout: 90,
			Retries: 3,
		},
		HealthCheck: models.HealthCheckSettings{
			Timeout: 60,
			Workers: 20,
		},
		GlobalHealthCheck: models.GlobalHealthCheckSettings{
			IntervalMinutes: intervalMinutes,
		},
		LogRetention: models.LogRetentionSettings{RetentionDays: 7, CompressionAfterDays: 1, CleanupIntervalHours: 24},
	}
}

func TestValidateSettings_healthCheckTTLs(t *testing.T) {
	h := &SettingsHandler{}

	cases := []struct {
		name      string
		orphanTTL int
		idleTTL   int
		wantErr   bool
	}{
		{"negative orphan", -1, 1440, true},
		{"negative idle", 360, -1, true},
		{"zero disables filter", 0, 0, false},
		{"defaults", 360, 1440, false},
		{"maximum", 10080, 10080, false},
		{"above maximum orphan", 10081, 1440, true},
		{"above maximum idle", 360, 10081, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := validBaseSettings(30)
			s.HealthCheck.OrphanTTLMinutes = c.orphanTTL
			s.HealthCheck.IdleTTLMinutes = c.idleTTL
			err := h.validateSettings(s)
			if c.wantErr && err == nil {
				t.Errorf("expected an error, got nil")
			}
			if !c.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateSettings_globalHealthCheckInterval(t *testing.T) {
	h := &SettingsHandler{}

	cases := []struct {
		interval int
		wantErr  bool
	}{
		{0, true},     // below minimum
		{1, false},    // minimum
		{30, false},   // default
		{1440, false}, // maximum
		{1441, true},  // above maximum
	}
	for _, c := range cases {
		err := h.validateSettings(validBaseSettings(c.interval))
		if c.wantErr && err == nil {
			t.Errorf("interval %d: expected an error, got nil", c.interval)
		}
		if !c.wantErr && err != nil {
			t.Errorf("interval %d: unexpected error: %v", c.interval, err)
		}
	}
}
