package repository

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

// openProtocolFilterTestDB is the env-gated test database for the protocol
// filter tests. It creates the minimal tables SyncPoolByFilters touches if
// missing and skips when ROTA_TEST_DSN is not set.
func openProtocolFilterTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("ROTA_TEST_DSN")
	if dsn == "" {
		t.Skip("ROTA_TEST_DSN not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test DB: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping test DB: %v", err)
	}
	t.Cleanup(pool.Close)

	statements := []string{
		`CREATE TABLE IF NOT EXISTS proxies (
			id SERIAL PRIMARY KEY,
			address VARCHAR(255) NOT NULL,
			protocol VARCHAR(20) NOT NULL DEFAULT 'http',
			username VARCHAR(255),
			password TEXT,
			status VARCHAR(20) NOT NULL DEFAULT 'idle',
			requests BIGINT NOT NULL DEFAULT 0,
			successful_requests BIGINT NOT NULL DEFAULT 0,
			failed_requests BIGINT NOT NULL DEFAULT 0,
			avg_response_time INTEGER DEFAULT 0,
			last_check TIMESTAMP,
			last_error TEXT,
			country_code VARCHAR(3),
			isp VARCHAR(255),
			tags TEXT[] DEFAULT '{}',
			created_at TIMESTAMP NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMP NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS proxy_pools (
			id               SERIAL PRIMARY KEY,
			name             VARCHAR(255) NOT NULL,
			description      TEXT,
			country_code     VARCHAR(3),
			region_name      VARCHAR(100),
			city_name        VARCHAR(100),
			rotation_method  VARCHAR(30) NOT NULL DEFAULT 'roundrobin',
			stick_count      INTEGER NOT NULL DEFAULT 10,
			health_check_url TEXT NOT NULL DEFAULT 'https://api.ipify.org',
			health_check_cron VARCHAR(100) NOT NULL DEFAULT '*/30 * * * *',
			health_check_enabled BOOLEAN NOT NULL DEFAULT true,
			auto_sync        BOOLEAN NOT NULL DEFAULT true,
			sync_mode        VARCHAR(10) NOT NULL DEFAULT 'auto',
			enabled          BOOLEAN NOT NULL DEFAULT true,
			created_at       TIMESTAMP NOT NULL DEFAULT NOW(),
			updated_at       TIMESTAMP NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS pool_proxies (
			pool_id   INTEGER NOT NULL,
			proxy_id  INTEGER NOT NULL,
			added_at  TIMESTAMP NOT NULL DEFAULT NOW(),
			PRIMARY KEY (pool_id, proxy_id)
		)`,
		`CREATE TABLE IF NOT EXISTS pool_geo_filters (
			id           SERIAL PRIMARY KEY,
			pool_id      INTEGER NOT NULL,
			country_code VARCHAR(3) NOT NULL,
			city_name    VARCHAR(100)
		)`,
		`CREATE TABLE IF NOT EXISTS pool_isp_filters (
			id      SERIAL PRIMARY KEY,
			pool_id INTEGER NOT NULL,
			isp     TEXT NOT NULL,
			UNIQUE (pool_id, isp)
		)`,
		`CREATE TABLE IF NOT EXISTS pool_tag_filters (
			id      SERIAL PRIMARY KEY,
			pool_id INTEGER NOT NULL,
			tag     TEXT NOT NULL,
			UNIQUE (pool_id, tag)
		)`,
		`CREATE TABLE IF NOT EXISTS pool_protocol_filters (
			id       SERIAL PRIMARY KEY,
			pool_id  INTEGER NOT NULL,
			protocol VARCHAR(10) NOT NULL,
			UNIQUE (pool_id, protocol)
		)`,
	}
	for _, stmt := range statements {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			pool.Close()
			t.Fatalf("create test tables: %v", err)
		}
	}
	return pool
}

// TestLoadFilters_PopulatesAllFilterKinds is a regression test for a bug
// where rows.Close() was called before iterating the tag query, so
// TagFilters came back empty. The dashboard edit form initializes from this
// data, so saving any pool edit wiped its tag filters. It also guards against
// filters leaking between pools loaded in the same batch.
func TestLoadFilters_PopulatesAllFilterKinds(t *testing.T) {
	db := openProtocolFilterTestDB(t)
	ctx := context.Background()
	repo := NewPoolRepository(&database.DB{Pool: db})

	newPool := func(name string) int {
		t.Helper()
		var id int
		err := db.QueryRow(ctx,
			`INSERT INTO proxy_pools (name, rotation_method, sync_mode)
			 VALUES ($1, 'roundrobin', 'auto') RETURNING id`, name,
		).Scan(&id)
		if err != nil {
			t.Fatalf("create pool: %v", err)
		}
		t.Cleanup(func() {
			cctx := context.Background()
			db.Exec(cctx, `DELETE FROM pool_geo_filters WHERE pool_id=$1`, id)
			db.Exec(cctx, `DELETE FROM pool_isp_filters WHERE pool_id=$1`, id)
			db.Exec(cctx, `DELETE FROM pool_tag_filters WHERE pool_id=$1`, id)
			db.Exec(cctx, `DELETE FROM pool_protocol_filters WHERE pool_id=$1`, id)
			db.Exec(cctx, `DELETE FROM proxy_pools WHERE id=$1`, id)
		})
		return id
	}

	poolA := newPool("load-filters-a")
	poolB := newPool("load-filters-b")

	if err := repo.SetGeoFilters(ctx, poolA, []models.GeoFilter{{CountryCode: "LI"}, {CountryCode: "VA", CityName: "Vatican"}}); err != nil {
		t.Fatalf("set geo filters A: %v", err)
	}
	if err := repo.SetISPFilters(ctx, poolA, []string{"isp-a"}); err != nil {
		t.Fatalf("set isp filters A: %v", err)
	}
	if err := repo.SetTagFilters(ctx, poolA, []string{"tag-a1", "tag-a2"}); err != nil {
		t.Fatalf("set tag filters A: %v", err)
	}
	if err := repo.SetProtocolFilters(ctx, poolA, []string{"http", "socks5"}); err != nil {
		t.Fatalf("set protocol filters A: %v", err)
	}
	// Pool B gets only tags: it must not receive pool A's other filters.
	if err := repo.SetTagFilters(ctx, poolB, []string{"tag-b"}); err != nil {
		t.Fatalf("set tag filters B: %v", err)
	}

	pools := []*models.ProxyPool{{ID: poolA}, {ID: poolB}}
	if err := repo.LoadFilters(ctx, pools); err != nil {
		t.Fatalf("load filters: %v", err)
	}

	a, b := pools[0], pools[1]

	assertStrSlice := func(field string, got, want []string) {
		t.Helper()
		got = append([]string(nil), got...)
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", field, got, want)
		}
	}

	assertStrSlice("a.TagFilters", a.TagFilters, []string{"tag-a1", "tag-a2"})
	assertStrSlice("a.ISPFilters", a.ISPFilters, []string{"isp-a"})
	assertStrSlice("a.ProtocolFilters", a.ProtocolFilters, []string{"http", "socks5"})
	if len(a.GeoFilters) != 2 || a.GeoFilters[0].CountryCode != "LI" ||
		a.GeoFilters[1].CountryCode != "VA" || a.GeoFilters[1].CityName != "Vatican" {
		t.Errorf("a.GeoFilters = %+v, want [LI {} VA Vatican]", a.GeoFilters)
	}

	// Cross-pool leakage guard: B has exactly its own tags and nothing else.
	assertStrSlice("b.TagFilters", b.TagFilters, []string{"tag-b"})
	if len(b.GeoFilters) != 0 || len(b.ISPFilters) != 0 || len(b.ProtocolFilters) != 0 {
		t.Errorf("pool B leaked filters from pool A: geo=%v isp=%v proto=%v",
			b.GeoFilters, b.ISPFilters, b.ProtocolFilters)
	}
}

// TestSyncPoolByFilters_ProtocolRestriction verifies the cross-cutting
// semantics: a protocol filter narrows each geo/ISP/tag query's result set
// (intersection), and a protocol-only pool selects by protocol alone.
func TestSyncPoolByFilters_ProtocolRestriction(t *testing.T) {
	db := openProtocolFilterTestDB(t)
	ctx := context.Background()
	repo := NewPoolRepository(&database.DB{Pool: db})

	const prefix = "proto-filter-"

	// Clean up leftovers from an earlier interrupted run (shared test DB).
	if _, err := db.Exec(ctx,
		`DELETE FROM pool_proxies WHERE proxy_id IN (SELECT id FROM proxies WHERE address LIKE $1)`,
		prefix+"%"); err != nil {
		t.Fatalf("clean pool_proxies: %v", err)
	}
	if _, err := db.Exec(ctx,
		`DELETE FROM proxies WHERE address LIKE $1`, prefix+"%"); err != nil {
		t.Fatalf("clean proxies: %v", err)
	}

	// Two countries x three protocols, uniquely addressable.
	type spec struct{ country, protocol string }
	specs := []spec{
		{"LI", "http"}, {"LI", "socks5"}, {"LI", "https"},
		{"VA", "http"}, {"VA", "socks5"}, {"VA", "https"},
	}
	ids := make(map[string]int, len(specs)) // "country|protocol" -> id
	for i, s := range specs {
		var id int
		err := db.QueryRow(ctx,
			`INSERT INTO proxies (address, protocol, status, country_code)
			 VALUES ($1, $2, 'active', $3) RETURNING id`,
			fmt.Sprintf("%s%d.invalid:8080", prefix, i), s.protocol, s.country,
		).Scan(&id)
		if err != nil {
			t.Fatalf("insert proxy %s/%s: %v", s.country, s.protocol, err)
		}
		ids[s.country+"|"+s.protocol] = id
	}
	allIDs := make([]int, 0, len(ids))
	for _, id := range ids {
		allIDs = append(allIDs, id)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		db.Exec(ctx, `DELETE FROM pool_proxies WHERE proxy_id = ANY($1::int[])`, allIDs)
		db.Exec(ctx, `DELETE FROM proxies WHERE id = ANY($1::int[])`, allIDs)
	})

	memberSet := func(t *testing.T, poolID int) map[int]bool {
		t.Helper()
		rows, err := db.Query(ctx, `SELECT proxy_id FROM pool_proxies WHERE pool_id=$1`, poolID)
		if err != nil {
			t.Fatalf("query membership: %v", err)
		}
		defer rows.Close()
		set := make(map[int]bool)
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan membership: %v", err)
			}
			set[id] = true
		}
		return set
	}

	// assertSubset/absent check our own rows only, so unrelated rows in the
	// shared DB cannot flake the assertions.
	assertIn := func(set map[int]bool, key string) {
		t.Helper()
		if !set[ids[key]] {
			t.Errorf("expected %s in pool membership, got %v", key, set)
		}
	}
	assertOut := func(set map[int]bool, key string) {
		t.Helper()
		if set[ids[key]] {
			t.Errorf("did not expect %s in pool membership, got %v", key, set)
		}
	}

	newPool := func(t *testing.T, name string) int {
		t.Helper()
		var id int
		err := db.QueryRow(ctx,
			`INSERT INTO proxy_pools (name, rotation_method, sync_mode)
			 VALUES ($1, 'roundrobin', 'auto') RETURNING id`, name,
		).Scan(&id)
		if err != nil {
			t.Fatalf("create pool: %v", err)
		}
		t.Cleanup(func() {
			db.Exec(context.Background(), `DELETE FROM proxy_pools WHERE id=$1`, id)
			db.Exec(context.Background(), `DELETE FROM pool_proxies WHERE pool_id=$1`, id)
		})
		return id
	}

	// Pool A: geo LI + protocol [socks5] → exactly the LI socks5 proxy.
	poolA := newPool(t, prefix+"a")
	if err := repo.SetGeoFilters(ctx, poolA, []models.GeoFilter{{CountryCode: "LI"}}); err != nil {
		t.Fatalf("set geo filters: %v", err)
	}
	if err := repo.SetProtocolFilters(ctx, poolA, []string{"socks5"}); err != nil {
		t.Fatalf("set protocol filters: %v", err)
	}
	total, _, err := repo.SyncPoolByFilters(ctx, models.ProxyPool{ID: poolA, SyncMode: "auto"})
	if err != nil {
		t.Fatalf("sync pool A: %v", err)
	}
	setA := memberSet(t, poolA)
	assertIn(setA, "LI|socks5")
	assertOut(setA, "LI|http")
	assertOut(setA, "LI|https")
	assertOut(setA, "VA|socks5")
	if total < 1 {
		t.Errorf("pool A total = %d, want >= 1", total)
	}

	// Pool B: protocol [http] only (no geo) → both http proxies, no others.
	poolB := newPool(t, prefix+"b")
	if err := repo.SetProtocolFilters(ctx, poolB, []string{"http"}); err != nil {
		t.Fatalf("set protocol filters: %v", err)
	}
	if _, _, err := repo.SyncPoolByFilters(ctx, models.ProxyPool{ID: poolB, SyncMode: "auto"}); err != nil {
		t.Fatalf("sync pool B: %v", err)
	}
	setB := memberSet(t, poolB)
	assertIn(setB, "LI|http")
	assertIn(setB, "VA|http")
	assertOut(setB, "LI|socks5")
	assertOut(setB, "LI|https")
	assertOut(setB, "VA|socks5")
	assertOut(setB, "VA|https")

	// Pool C: geo VA, no protocol filter → regression guard: all VA
	// protocols are included (behavior unchanged without a protocol filter).
	poolC := newPool(t, prefix+"c")
	if err := repo.SetGeoFilters(ctx, poolC, []models.GeoFilter{{CountryCode: "VA"}}); err != nil {
		t.Fatalf("set geo filters: %v", err)
	}
	if _, _, err := repo.SyncPoolByFilters(ctx, models.ProxyPool{ID: poolC, SyncMode: "auto"}); err != nil {
		t.Fatalf("sync pool C: %v", err)
	}
	setC := memberSet(t, poolC)
	assertIn(setC, "VA|http")
	assertIn(setC, "VA|socks5")
	assertIn(setC, "VA|https")
	assertOut(setC, "LI|http")
}
