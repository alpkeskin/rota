package config

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestDSNKeepsSpecialCharacters(t *testing.T) {
	for _, v := range []string{"plain", `a\b`, `ab\`, "a b", "a'b", `\'`, "a=b@#%c"} {
		d := DatabaseConfig{Host: "h", Port: 5432, User: v, Password: v, Name: v, SSLMode: "disable"}
		c, err := pgx.ParseConfig(d.DSN())
		if err != nil {
			t.Errorf("%q: %v", v, err)
			continue
		}
		if c.User != v || c.Password != v || c.Database != v || c.Host != "h" {
			t.Errorf("%q: got user=%q password=%q database=%q host=%q", v, c.User, c.Password, c.Database, c.Host)
		}
	}
}
