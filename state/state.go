package state

import (
	"context"
	"fmt"

	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect opens a connection pool to the state store and runs schema migrations.
// Call pool.Close() when the test finishes.
func Connect(dsn string, tel *telemetry.Telemetry) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		return nil, fmt.Errorf("state connect: %w", err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		return nil, fmt.Errorf("state ping: %w", err)
	}
	if err := migrate(context.Background(), pool); err != nil {
		pool.Close()
		return nil, err
	}
	tel.Logger.Info("state store connected")
	return pool, nil
}

// migrate is safe to call on every startup — CREATE TABLE IF NOT EXISTS is idempotent.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS runs (
			id         UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
			scenario   TEXT         NOT NULL,
			seed       BIGINT       NOT NULL,
			cloud      TEXT         NOT NULL,
			provider   TEXT         NOT NULL,
			started_at TIMESTAMPTZ  NOT NULL DEFAULT now(),
			ended_at   TIMESTAMPTZ,
			passed     BOOLEAN,
			workflow_id          TEXT,
			region               TEXT,
			instance_class       TEXT,
			vcpu                 FLOAT8,
			memory_mib           INT,
			disk_gib             INT,
			postgres_version     TEXT,
			high_availability    BOOLEAN,
			repetitions          INT,
			pg_parameters        JSONB        NOT NULL DEFAULT '{}',
			provision_started_at TIMESTAMPTZ,
			ready_at             TIMESTAMPTZ,
			delete_started_at    TIMESTAMPTZ,
			deleted_at           TIMESTAMPTZ
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate runs table: %w", err)
	}

	// probe_interval_ms is the resolution of the two downtime figures, so rows
	// recorded at different intervals are not comparable and the query has to be
	// able to tell. UNIQUE (run_id, repetition) makes a retried insert a no-op.
	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS downtime_results (
			id                    UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
			run_id                UUID        NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
			provider              TEXT        NOT NULL,
			disruption            TEXT        NOT NULL,
			repetition            INT         NOT NULL,
			disrupted_at          TIMESTAMPTZ NOT NULL,
			usable_again_at       TIMESTAMPTZ NOT NULL,
			readable_downtime_ms FLOAT8      NOT NULL,
			writable_downtime_ms  FLOAT8      NOT NULL,
			lost_commits          BIGINT      NOT NULL,
			probe_interval_ms     FLOAT8      NOT NULL,
			probe_failures        INT         NOT NULL,
			probe_errors          JSONB       NOT NULL,
			created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (run_id, repetition)
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate downtime_results table: %w", err)
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS tpcc_results (
			id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
			run_id           UUID        NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
			provider          TEXT        NOT NULL,
			high_availability BOOLEAN     NOT NULL,
			repetition       INT         NOT NULL,
			warehouses       INT         NOT NULL,
			virtual_users    INT         NOT NULL,
			rampup_seconds   INT         NOT NULL,
			duration_seconds INT         NOT NULL,
			build_seconds    FLOAT8      NOT NULL,
			nopm             FLOAT8      NOT NULL,
			tpm              FLOAT8      NOT NULL,
			neword_p50_ms    FLOAT8      NOT NULL,
			neword_p95_ms    FLOAT8      NOT NULL,
			neword_p99_ms    FLOAT8      NOT NULL,
			select1_p50_ms   FLOAT8,
			select1_p95_ms   FLOAT8,
			metrics          JSONB       NOT NULL,
			created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (run_id, repetition)
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate tpcc_results table: %w", err)
	}

	// Rename the peak search tables of installations created before the rename.
	for _, stmt := range []string{
		`ALTER TABLE IF EXISTS searches RENAME TO peak_throughput_results`,
		`ALTER TABLE IF EXISTS search_trials RENAME TO peak_throughput_trials`,
	} {
		if _, err = pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("rename peak search tables: %w", err)
		}
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS pgbench_results (
			id                  UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
			run_id              UUID        NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
			provider            TEXT        NOT NULL,
			high_availability   BOOLEAN     NOT NULL,
			workload            TEXT        NOT NULL,
			workload_variables  JSONB       NOT NULL,
			workload_hash       TEXT        NOT NULL,
			repetition          INT         NOT NULL,
			clients             INT         NOT NULL,
			rampup_seconds      INT         NOT NULL,
			duration_seconds    INT         NOT NULL,
			build_seconds       FLOAT8      NOT NULL,
			tps                 FLOAT8      NOT NULL,
			failed_transactions BIGINT      NOT NULL,
			latency_p95_ms      FLOAT8      NOT NULL,
			select1_p95_ms      FLOAT8,
			metrics             JSONB       NOT NULL,
			created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (run_id, repetition, clients)
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate pgbench_results table: %w", err)
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS peak_throughput_results (
			id                 UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
			run_id             UUID        NOT NULL UNIQUE REFERENCES runs(id) ON DELETE CASCADE,
			tool               TEXT        NOT NULL,
			provider           TEXT        NOT NULL,
			high_availability  BOOLEAN     NOT NULL,
			warehouses         INT,
			scale              INT,
			rampup_seconds     INT         NOT NULL,
			duration_seconds   INT         NOT NULL,
			build_seconds      FLOAT8      NOT NULL,
			min_clients        INT         NOT NULL,
			max_clients        INT         NOT NULL,
			threshold          FLOAT8      NOT NULL,
			peak_clients       INT         NOT NULL,
			peak_throughput    FLOAT8      NOT NULL,
			saturation_clients INT         NOT NULL,
			decline_clients    INT,
			trials             INT         NOT NULL,
			drift              FLOAT8      NOT NULL,
			created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate peak_throughput_results table: %w", err)
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS peak_throughput_trials (
			id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
			run_id     UUID        NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
			trial      INT         NOT NULL,
			clients    INT         NOT NULL,
			repeat     BOOLEAN     NOT NULL,
			throughput FLOAT8      NOT NULL,
			metrics    JSONB       NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (run_id, trial)
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate peak_throughput_trials table: %w", err)
	}

	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS clusters (
			id               TEXT        PRIMARY KEY,
			provider         TEXT        NOT NULL,
			dsn              TEXT        NOT NULL,
			scenario         TEXT        NOT NULL DEFAULT '',
			status           TEXT        NOT NULL,
			provisioned_at   TIMESTAMPTZ NOT NULL,
			deprovisioned_at TIMESTAMPTZ,
			heartbeat_at     TIMESTAMPTZ
		)
	`)
	if err != nil {
		return fmt.Errorf("migrate clusters table: %w", err)
	}

	// Add columns for existing installations created before these fields existed.
	for _, stmt := range []string{
		`ALTER TABLE clusters ADD COLUMN IF NOT EXISTS scenario TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE clusters ADD COLUMN IF NOT EXISTS heartbeat_at TIMESTAMPTZ`,
	} {
		if _, err = pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("migrate clusters table: %w", err)
		}
	}

	// Drop columns that existing installations still have.
	for _, stmt := range []string{
		`ALTER TABLE downtime_results DROP COLUMN IF EXISTS sync_ended_at`,
		`ALTER TABLE downtime_results DROP COLUMN IF EXISTS full_recovery_ms`,
	} {
		if _, err = pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("migrate downtime_results table: %w", err)
		}
	}

	return nil
}
