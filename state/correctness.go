package state

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunConfig describes the run StartRun records.
type RunConfig struct {
	Seed             int64
	Scenario         string
	Cloud            string
	Provider         string
	WorkflowID       string
	VCPU             float64
	MemoryMiB        int
	DiskGiB          int
	PostgresVersion  string
	HighAvailability bool
	Repetitions      int               // 0 for a run without repetitions
	PGParameters     map[string]string // requested Postgres parameters by name, in base units
}

// RunEnd is what End records: whether the run passed, where and on what the
// database ran, and when each phase of its life happened. Empty strings and
// zero times are stored as NULL.
type RunEnd struct {
	Passed             bool
	Region             string
	InstanceClass      string
	ProvisionStartedAt time.Time
	ReadyAt            time.Time
	DeleteStartedAt    time.Time
	DeletedAt          time.Time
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
	pgParameters := cfg.PGParameters
	if pgParameters == nil {
		pgParameters = map[string]string{}
	}
	encodedPGParameters, err := json.Marshal(pgParameters)
	if err != nil {
		return nil, fmt.Errorf("StartRun: encode pg parameters: %w", err)
	}
	var id uuid.UUID
	err = pool.QueryRow(ctx,
		`INSERT INTO runs (scenario, seed, cloud, provider, started_at, workflow_id,
		                   vcpu, memory_mib, disk_gib, postgres_version, high_availability, repetitions, pg_parameters)
		 VALUES ($1, $2, $3, $4, now(), NULLIF($5, ''), $6, $7, $8, NULLIF($9, ''), $10, NULLIF($11, 0), $12)
		 RETURNING id`,
		cfg.Scenario, cfg.Seed, cfg.Cloud, cfg.Provider, cfg.WorkflowID,
		cfg.VCPU, cfg.MemoryMiB, cfg.DiskGiB, cfg.PostgresVersion, cfg.HighAvailability, cfg.Repetitions, encodedPGParameters,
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

// End closes the run with what end records.
func (r *Run) End(ctx context.Context, end RunEnd) error {
	_, err := r.Pool.Exec(ctx,
		`UPDATE runs SET ended_at = now(), passed = $1, region = NULLIF($2, ''), instance_class = NULLIF($3, ''),
		        provision_started_at = $4, ready_at = $5, delete_started_at = $6, deleted_at = $7
		 WHERE id = $8`,
		end.Passed, end.Region, end.InstanceClass,
		timeOrNull(end.ProvisionStartedAt), timeOrNull(end.ReadyAt),
		timeOrNull(end.DeleteStartedAt), timeOrNull(end.DeletedAt), r.ID,
	)
	if err != nil {
		return fmt.Errorf("End run %s: %w", r.ID, err)
	}
	r.Logger.Info("run ended", "run_id", r.ID, "passed", end.Passed)
	return nil
}

// timeOrNull returns nil for the zero time, so it is stored as NULL.
func timeOrNull(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
