package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/alpkeskin/rota/core/internal/database"
	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ProxyRepository handles proxy database operations
type ProxyRepository struct {
	db *database.DB
}

// NewProxyRepository creates a new ProxyRepository
func NewProxyRepository(db *database.DB) *ProxyRepository {
	return &ProxyRepository{db: db}
}

// GetDB returns the database instance
func (r *ProxyRepository) GetDB() *database.DB {
	return r.db
}

// List retrieves proxies with pagination and filters
func (r *ProxyRepository) List(ctx context.Context, page, limit int, search, status, protocol, countryCode, sortField, sortOrder string) ([]models.ProxyWithStats, int, error) {
	// Build WHERE clause
	whereClauses := []string{}
	args := []interface{}{}
	argPos := 1

	if search != "" {
		// Use both ILIKE for simple search and to_tsvector for full-text search
		whereClauses = append(whereClauses, fmt.Sprintf("(address ILIKE $%d OR to_tsvector('simple', address) @@ plainto_tsquery('simple', $%d))", argPos, argPos))
		args = append(args, "%"+search+"%")
		argPos++
	}

	if status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("status = $%d", argPos))
		args = append(args, status)
		argPos++
	}

	if protocol != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("protocol = $%d", argPos))
		args = append(args, protocol)
		argPos++
	}

	if countryCode != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("country_code = $%d", argPos))
		args = append(args, countryCode)
		argPos++
	}

	whereClause := ""
	if len(whereClauses) > 0 {
		whereClause = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	// Validate and set sort field
	validSortFields := map[string]bool{
		"address":           true,
		"status":            true,
		"requests":          true,
		"avg_response_time": true,
		"last_check":        true,
		"created_at":        true,
	}

	if !validSortFields[sortField] {
		sortField = "created_at"
	}

	if sortOrder != "asc" && sortOrder != "desc" {
		sortOrder = "desc"
	}

	// Proxies without a check timestamp sort last in both directions
	// (Postgres defaults to NULLS FIRST for DESC, so be explicit).
	sortSuffix := ""
	if sortField == "last_check" {
		sortSuffix = " NULLS LAST"
	}

	// Count total
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM proxies %s", whereClause)
	var total int
	if err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count proxies: %w", err)
	}

	// Get proxies
	offset := (page - 1) * limit
	query := fmt.Sprintf(`
		SELECT
			id, address, protocol, username, status,
			requests, successful_requests, failed_requests,
			avg_response_time, last_check,
			country_code, country_name, region_name, city_name, isp,
			COALESCE(tags, '{}') AS tags,
			created_at, updated_at
		FROM proxies
		%s
		ORDER BY %s %s%s
		LIMIT $%d OFFSET $%d
	`, whereClause, sortField, sortOrder, sortSuffix, argPos, argPos+1)

	args = append(args, limit, offset)

	rows, err := r.db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list proxies: %w", err)
	}
	defer rows.Close()

	proxies := []models.ProxyWithStats{}
	for rows.Next() {
		var p models.Proxy
		err := rows.Scan(
			&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Status,
			&p.Requests, &p.SuccessfulRequests, &p.FailedRequests,
			&p.AvgResponseTime, &p.LastCheck,
			&p.CountryCode, &p.CountryName, &p.RegionName, &p.CityName, &p.ISP,
			&p.Tags,
			&p.CreatedAt, &p.UpdatedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan proxy: %w", err)
		}

		// Calculate success rate
		successRate := 0.0
		if p.Requests > 0 {
			successRate = (float64(p.SuccessfulRequests) / float64(p.Requests)) * 100
		}

		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}

		proxies = append(proxies, models.ProxyWithStats{
			ID:              p.ID,
			Address:         p.Address,
			Protocol:        p.Protocol,
			Username:        p.Username,
			Status:          p.Status,
			Requests:        p.Requests,
			SuccessRate:     successRate,
			AvgResponseTime: p.AvgResponseTime,
			LastCheck:       p.LastCheck,
			CountryCode:     p.CountryCode,
			CountryName:     p.CountryName,
			RegionName:      p.RegionName,
			CityName:        p.CityName,
			ISP:             p.ISP,
			Tags:            tags,
			CreatedAt:       p.CreatedAt,
			UpdatedAt:       p.UpdatedAt,
		})
	}

	return proxies, total, nil
}

// GetByID retrieves a proxy by ID
func (r *ProxyRepository) GetByID(ctx context.Context, id int) (*models.Proxy, error) {
	query := `
		SELECT
			id, address, protocol, username, password, status,
			requests, successful_requests, failed_requests,
			avg_response_time, last_check, last_error,
			country_code, country_name, region_name, city_name, isp,
			COALESCE(tags, '{}') AS tags,
			created_at, updated_at
		FROM proxies
		WHERE id = $1
	`

	var p models.Proxy
	err := r.db.Pool.QueryRow(ctx, query, id).Scan(
		&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Password, &p.Status,
		&p.Requests, &p.SuccessfulRequests, &p.FailedRequests,
		&p.AvgResponseTime, &p.LastCheck, &p.LastError,
		&p.CountryCode, &p.CountryName, &p.RegionName, &p.CityName, &p.ISP,
		&p.Tags,
		&p.CreatedAt, &p.UpdatedAt,
	)

	if err == pgx.ErrNoRows {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
	return &p, nil
}

// Create creates a new proxy
func (r *ProxyRepository) Create(ctx context.Context, req models.CreateProxyRequest) (*models.Proxy, error) {
	tags := req.Tags
	if tags == nil {
		tags = []string{}
	}
	query := `
		INSERT INTO proxies (address, protocol, username, password, tags, source_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, address, protocol, username, status, tags, created_at, updated_at
	`

	var p models.Proxy
	err := r.db.Pool.QueryRow(ctx, query, req.Address, req.Protocol, req.Username, req.Password, tags, req.SourceID).Scan(
		&p.ID, &p.Address, &p.Protocol, &p.Username, &p.Status, &p.Tags, &p.CreatedAt, &p.UpdatedAt,
	)

	if err != nil {
		// Check if it's a unique constraint violation
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("proxy with address %s and protocol %s already exists", req.Address, req.Protocol)
		}
		return nil, fmt.Errorf("failed to create proxy: %w", err)
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
	return &p, nil
}

// upsertBatchSize bounds one INSERT ... SELECT unnest(...) statement.
const upsertBatchSize = 1000

// UpsertMany creates or updates proxies in batches (source imports). Existing
// rows keep their auth/source unless the request sets them; req.Tags is not
// applied (source lines carry no tags). A rejected batch is retried row by
// row, so one bad line does not drop the rest. It returns the number of new
// rows, the number of rejected rows and the first rejection error.
func (r *ProxyRepository) UpsertMany(ctx context.Context, reqs []models.CreateProxyRequest) (created, failed int, err error) {
	// One statement cannot touch the same (address, protocol) twice: keep the
	// last occurrence, which is what the old row-by-row upsert ended with.
	idx := make(map[[2]string]int, len(reqs))
	uniq := make([]models.CreateProxyRequest, 0, len(reqs))
	for _, req := range reqs {
		k := [2]string{req.Address, req.Protocol}
		if i, ok := idx[k]; ok {
			uniq[i] = req
			continue
		}
		idx[k] = len(uniq)
		uniq = append(uniq, req)
	}

	for start := 0; start < len(uniq); start += upsertBatchSize {
		chunk := uniq[start:min(start+upsertBatchSize, len(uniq))]
		n, batchErr := r.upsertBatch(ctx, chunk)
		if batchErr == nil {
			created += n
			continue
		}
		if ctx.Err() != nil {
			return created, failed + len(uniq) - start, ctx.Err()
		}
		for i := range chunk {
			n, rowErr := r.upsertBatch(ctx, chunk[i:i+1])
			if rowErr != nil {
				failed++
				if err == nil {
					err = fmt.Errorf("%s: %w", chunk[i].Address, rowErr)
				}
				continue
			}
			created += n
		}
	}
	return created, failed, err
}

func (r *ProxyRepository) upsertBatch(ctx context.Context, reqs []models.CreateProxyRequest) (int, error) {
	addrs := make([]string, len(reqs))
	protos := make([]string, len(reqs))
	users := make([]*string, len(reqs))
	passes := make([]*string, len(reqs))
	sources := make([]*int, len(reqs))
	for i, req := range reqs {
		addrs[i], protos[i], users[i], passes[i], sources[i] = req.Address, req.Protocol, req.Username, req.Password, req.SourceID
	}
	rows, err := r.db.Pool.Query(ctx, `
		INSERT INTO proxies (address, protocol, username, password, source_id)
		SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::int[])
		ON CONFLICT (address, protocol) DO UPDATE SET
			username   = COALESCE(EXCLUDED.username, proxies.username),
			password   = COALESCE(EXCLUDED.password, proxies.password),
			source_id  = COALESCE(EXCLUDED.source_id, proxies.source_id),
			updated_at = NOW()
		RETURNING (xmax = 0)`, addrs, protos, users, passes, sources)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	created := 0
	for rows.Next() {
		var inserted bool
		if err := rows.Scan(&inserted); err != nil {
			return 0, err
		}
		if inserted {
			created++
		}
	}
	return created, rows.Err()
}

// DeleteAll removes all proxies from the database. Returns count deleted.
func (r *ProxyRepository) DeleteAll(ctx context.Context) (int, error) {
	tag, err := r.db.Pool.Exec(ctx, `DELETE FROM proxies`)
	if err != nil {
		return 0, fmt.Errorf("failed to delete all proxies: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// DeleteDeadProxies removes proxies that have been in failed status for more than maxDays days
// and optionally those with success rate below minSuccessRate (0 = disabled)
func (r *ProxyRepository) DeleteDeadProxies(ctx context.Context, maxFailedDays int, minSuccessRate float64) (int, error) {
	var total int64
	// Delete by failed duration
	if maxFailedDays > 0 {
		tag, err := r.db.Pool.Exec(ctx, `
			DELETE FROM proxies
			WHERE status = 'failed'
			  AND last_check < NOW() - make_interval(days => $1)`,
			maxFailedDays)
		if err != nil {
			return 0, fmt.Errorf("failed to delete dead proxies by age: %w", err)
		}
		total += tag.RowsAffected()
	}
	// Delete by success rate (only proxies with enough requests to be meaningful: >= 10)
	if minSuccessRate > 0 {
		tag, err := r.db.Pool.Exec(ctx, `
			DELETE FROM proxies
			WHERE requests >= 10
			  AND (successful_requests::float / requests::float * 100) < $1`,
			minSuccessRate)
		if err != nil {
			return 0, fmt.Errorf("failed to delete dead proxies by success rate: %w", err)
		}
		total += tag.RowsAffected()
	}
	return int(total), nil
}

// CountFailedProxies returns the number of proxies with status = 'failed'.
func (r *ProxyRepository) CountFailedProxies(ctx context.Context) (int, error) {
	var count int
	if err := r.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM proxies WHERE status = 'failed'`,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("failed to count failed proxies: %w", err)
	}
	return count, nil
}

// DeleteFailedProxiesBatch deletes up to batchSize failed proxies in one
// transaction. Returns the number actually deleted (0 = nothing left).
// FOR UPDATE SKIP LOCKED keeps concurrent health checks from blocking on the
// batch (and vice versa): locked rows are skipped, not waited for.
func (r *ProxyRepository) DeleteFailedProxiesBatch(ctx context.Context, batchSize int) (int, error) {
	tag, err := r.db.Pool.Exec(ctx, `
		WITH batch AS (
			SELECT id FROM proxies
			WHERE status = 'failed'
			ORDER BY id
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		DELETE FROM proxies
		WHERE id IN (SELECT id FROM batch)
	`, batchSize)
	if err != nil {
		return 0, fmt.Errorf("failed to delete failed proxies batch: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// Update updates a proxy
func (r *ProxyRepository) Update(ctx context.Context, id int, req models.UpdateProxyRequest) (*models.Proxy, error) {
	tags := req.Tags
	if tags == nil {
		tags = []string{}
	}
	// password: nil keeps the stored value (it is never sent back to clients,
	// so an edit form can't round-trip it); "" clears it explicitly.
	query := `
		UPDATE proxies
		SET address    = COALESCE(NULLIF($1, ''), address),
		    protocol   = COALESCE(NULLIF($2, ''), protocol),
		    username   = $3,
		    password   = COALESCE($4, password),
		    tags       = $5,
		    updated_at = NOW()
		WHERE id = $6
		RETURNING id, address, protocol, status, COALESCE(tags,'{}'), updated_at
	`

	var p models.Proxy
	err := r.db.Pool.QueryRow(ctx, query, req.Address, req.Protocol, req.Username, req.Password, tags, id).Scan(
		&p.ID, &p.Address, &p.Protocol, &p.Status, &p.Tags, &p.UpdatedAt,
	)

	if err == pgx.ErrNoRows {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("failed to update proxy: %w", err)
	}

	return &p, nil
}

// BulkUpdateTags adds and/or removes tags on multiple proxies in one statement.
// Added tags are deduplicated; removals win over additions of the same tag.
func (r *ProxyRepository) BulkUpdateTags(ctx context.Context, ids []int, add, remove []string) (int, error) {
	if add == nil {
		add = []string{}
	}
	if remove == nil {
		remove = []string{}
	}
	query := `
		UPDATE proxies
		SET tags = (
			SELECT COALESCE(array_agg(DISTINCT t ORDER BY t), '{}')
			FROM unnest(COALESCE(tags, '{}') || $2::text[]) AS t
			WHERE t <> ALL($3::text[])
		),
		    updated_at = NOW()
		WHERE id = ANY($1::int[])
	`
	result, err := r.db.Pool.Exec(ctx, query, ids, add, remove)
	if err != nil {
		return 0, fmt.Errorf("failed to bulk update tags: %w", err)
	}
	return int(result.RowsAffected()), nil
}

// Delete deletes a proxy by ID
func (r *ProxyRepository) Delete(ctx context.Context, id int) error {
	query := `DELETE FROM proxies WHERE id = $1`
	_, err := r.db.Pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete proxy: %w", err)
	}
	return nil
}

// BulkDelete deletes multiple proxies
func (r *ProxyRepository) BulkDelete(ctx context.Context, ids []int) (int, error) {
	query := `DELETE FROM proxies WHERE id = ANY($1)`
	result, err := r.db.Pool.Exec(ctx, query, ids)
	if err != nil {
		return 0, fmt.Errorf("failed to bulk delete proxies: %w", err)
	}
	return int(result.RowsAffected()), nil
}

// GetStats retrieves overall proxy statistics
func (r *ProxyRepository) GetStats(ctx context.Context) (map[string]interface{}, error) {
	query := `
		SELECT
			COUNT(*) as total,
			COUNT(*) FILTER (WHERE status = 'active') as active,
			COUNT(*) FILTER (WHERE status = 'failed') as failed,
			COUNT(*) FILTER (WHERE status = 'idle') as idle,
			COALESCE(SUM(requests), 0) as total_requests,
			COALESCE(AVG(avg_response_time), 0) as avg_response_time
		FROM proxies
	`

	var stats struct {
		Total           int
		Active          int
		Failed          int
		Idle            int
		TotalRequests   int64
		AvgResponseTime float64
	}

	err := r.db.Pool.QueryRow(ctx, query).Scan(
		&stats.Total, &stats.Active, &stats.Failed, &stats.Idle,
		&stats.TotalRequests, &stats.AvgResponseTime,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to get stats: %w", err)
	}

	return map[string]interface{}{
		"total":             stats.Total,
		"active":            stats.Active,
		"failed":            stats.Failed,
		"idle":              stats.Idle,
		"total_requests":    stats.TotalRequests,
		"avg_response_time": int(stats.AvgResponseTime),
	}, nil
}

// GetAllActive retrieves all active proxies
func (r *ProxyRepository) GetAllActive(ctx context.Context) ([]models.ProxyStatusSimple, error) {
	query := `
		SELECT
			id, address, status, requests,
			successful_requests, failed_requests
		FROM proxies
		WHERE status = 'active'
		ORDER BY address
	`

	rows, err := r.db.Pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to get active proxies: %w", err)
	}
	defer rows.Close()

	proxies := []models.ProxyStatusSimple{}
	for rows.Next() {
		var p struct {
			ID                 int
			Address            string
			Status             string
			Requests           int64
			SuccessfulRequests int64
			FailedRequests     int64
		}

		err := rows.Scan(&p.ID, &p.Address, &p.Status, &p.Requests, &p.SuccessfulRequests, &p.FailedRequests)
		if err != nil {
			return nil, fmt.Errorf("failed to scan proxy: %w", err)
		}

		successRate := 0.0
		if p.Requests > 0 {
			successRate = (float64(p.SuccessfulRequests) / float64(p.Requests)) * 100
		}

		proxies = append(proxies, models.ProxyStatusSimple{
			ID:          fmt.Sprintf("%d", p.ID),
			Address:     p.Address,
			Status:      p.Status,
			Requests:    p.Requests,
			SuccessRate: successRate,
		})
	}

	return proxies, nil
}
