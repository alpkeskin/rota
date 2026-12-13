package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
)

func TestEffectiveTarget(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 7, 0, 0, time.UTC)
	client := providers.Target{City: "paris"}
	if got := EffectiveTarget(nil, client, 1, 2, now); got != client {
		t.Errorf("nil default: %+v", got)
	}
	def := &models.PoolTarget{Country: "us", City: "london"}
	if got := EffectiveTarget(def, client, 1, 2, now); got != (providers.Target{Country: "us", City: "paris"}) {
		t.Errorf("override: %+v", got)
	}

	sticky := &models.PoolTarget{StickyMinutes: 30}
	window := now.Unix() / int64(30*60)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%d|%d||", 1, 2, window)))
	want := providers.Target{Session: hex.EncodeToString(sum[:])[:16], TTL: 30 * time.Minute}
	got := EffectiveTarget(sticky, providers.Target{}, 1, 2, now)
	if got != want {
		t.Errorf("sticky: %+v, want %+v", got, want)
	}
	if again := EffectiveTarget(sticky, providers.Target{}, 1, 2, now.Add(10*time.Minute)); again != got {
		t.Errorf("same window must keep the session: %+v vs %+v", again, got)
	}
	if next := EffectiveTarget(sticky, providers.Target{}, 1, 2, now.Add(30*time.Minute)); next.Session == got.Session {
		t.Error("next window must rotate the session")
	}
	// A session pins an exit, so another location must get another session.
	us := EffectiveTarget(sticky, providers.Target{Country: "us"}, 1, 2, now)
	de := EffectiveTarget(sticky, providers.Target{Country: "de"}, 1, 2, now)
	if us.Session == de.Session || us.Session == got.Session {
		t.Errorf("sessions must differ by location: none %s, us %s, de %s", got.Session, us.Session, de.Session)
	}
	if own := EffectiveTarget(sticky, providers.Target{Session: "mine"}, 1, 2, now); own.Session != "mine" || own.TTL != 0 {
		t.Errorf("client session wins: %+v", own)
	}
}
