package state

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunConfig describes the run StartRun records.
type RunConfig struct {
	Seed     int64
	Scenario string
	Cloud    string
	Provider string
}

// Never use Pool to query the database under test.
type Run struct {
	Pool     *pgxpool.Pool
	ID       uuid.UUID
	Scenario string
	Seed     int64
	Cloud    string
	Provider string
	Logger   *slog.Logger
}

// ended_at and passed are left NULL until End is called.
// Call defer run.End(ctx, !t.Failed()) immediately after so the run is always closed.
func StartRun(ctx context.Context, pool *pgxpool.Pool, cfg RunConfig, tel *telemetry.Telemetry) (*Run, error) {
	var id uuid.UUID
	err := pool.QueryRow(ctx,
		`INSERT INTO runs (scenario, seed, cloud, provider, started_at)
		 VALUES ($1, $2, $3, $4, now())
		 RETURNING id`,
		cfg.Scenario, cfg.Seed, cfg.Cloud, cfg.Provider,
	).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("StartRun: %w", err)
	}

	logger := tel.Logger.With("package", "state")
	logger.Info("run started", "run_id", id, "scenario", cfg.Scenario, "seed", cfg.Seed, "cloud", cfg.Cloud, "provider", cfg.Provider)

	return &Run{
		Pool:     pool,
		ID:       id,
		Scenario: cfg.Scenario,
		Seed:     cfg.Seed,
		Cloud:    cfg.Cloud,
		Provider: cfg.Provider,
		Logger:   logger,
	}, nil
}

// Call with passed = !t.Failed() so the result reflects whether any assertion fired.
func (r *Run) End(ctx context.Context, passed bool) error {
	_, err := r.Pool.Exec(ctx,
		`UPDATE runs SET ended_at = now(), passed = $1 WHERE id = $2`,
		passed, r.ID,
	)
	if err != nil {
		return fmt.Errorf("End run %s: %w", r.ID, err)
	}
	r.Logger.Info("run ended", "run_id", r.ID, "passed", passed)
	return nil
}
