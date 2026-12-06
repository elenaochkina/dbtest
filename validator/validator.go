package validator

import (
	"context"
	"fmt"
	"time"

	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Fingerprint returns a content hash over every row of the named table, in
// deterministic order.
// The table name is interpolated rather than parameterised (pgx has no
// identifier parameters), so only call this with trusted, hardcoded table names.
func Fingerprint(ctx context.Context, db *pgxpool.Pool, table string, tel *telemetry.Telemetry) (string, error) {
	start := time.Now()
	// #nosec G201 — table name comes from trusted code, not user input
	query := fmt.Sprintf(`SELECT COALESCE(md5(string_agg(t::text, ',' ORDER BY t::text)), '') FROM %s t`, table)
	var digest string
	if err := db.QueryRow(ctx, query).Scan(&digest); err != nil {
		return "", fmt.Errorf("fingerprint %s: %w", table, err)
	}
	if tel != nil {
		tel.Metrics.ChecksumDuration.Observe(time.Since(start).Seconds())
		tel.Logger.With("package", "validator").Info("fingerprint computed",
			"table", table, "digest", digest, "latency_seconds", time.Since(start).Seconds())
	}
	return digest, nil
}
