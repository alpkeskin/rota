package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/internal/providers"
)

// EffectiveTarget merges a pool's default target with the client's: each
// field the client sets wins. A sticky pool without a client session gets a
// session derived from user, pool and time window, so the same user keeps
// the same exit for StickyMinutes without Rota storing anything.
func EffectiveTarget(def *models.PoolTarget, client providers.Target, userID, poolID int, now time.Time) providers.Target {
	if def == nil {
		return client
	}
	t := client
	if t.Country == "" {
		t.Country = def.Country
		if t.City == "" {
			t.City = def.City
		}
	}
	if t.Session == "" && def.StickyMinutes > 0 {
		window := now.Unix() / int64(def.StickyMinutes*60)
		// The location is part of the key: a session pins an exit, so another
		// country or city must not reuse it.
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%d|%d|%s|%s", userID, poolID, window, t.Country, t.City)))
		t.Session = hex.EncodeToString(sum[:])[:16]
		t.TTL = time.Duration(def.StickyMinutes) * time.Minute
	}
	return t
}
