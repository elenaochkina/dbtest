package state

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PeakThroughputRow is the result of one peak search.
type PeakThroughputRow struct {
	BenchmarkTool     string
	Provider          string
	HighAvailability  bool
	Warehouses        *int // hammerdb only
	Scale             *int // pgbench only
	RampUpSeconds     int
	DurationSeconds   int
	BuildSeconds      float64
	MinClients        int
	MaxClients        int
	Threshold         float64
	PeakClients       int
	PeakThroughput    float64 // NOPM for hammerdb, TPS for pgbench
	SaturationClients int
	DeclineClients    *int // nil when throughput never fell below the threshold
	Trials            int  // not counting the drift run
	Drift             float64
}

// PeakThroughputTrialRow is one timed run of a peak search.
type PeakThroughputTrialRow struct {
	Clients    int
	Repeat     bool // the final drift run
	Throughput float64
	Metrics    map[string]float64
}

// SavePeakThroughput writes a peak search's trials, numbered in run order, and its result
// in one transaction. A repeated save is a no-op.
func SavePeakThroughput(ctx context.Context, pool *pgxpool.Pool, runID uuid.UUID, result PeakThroughputRow, trials []PeakThroughputTrialRow) error {
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for i, trial := range trials {
			metrics, err := json.Marshal(trial.Metrics)
			if err != nil {
				return fmt.Errorf("encode metrics: %w", err)
			}
			_, err = tx.Exec(ctx,
				`INSERT INTO peak_throughput_trials (run_id, trial, clients, repeat, throughput, metrics)
				 VALUES ($1, $2, $3, $4, $5, $6)
				 ON CONFLICT (run_id, trial) DO NOTHING`,
				runID, i+1, trial.Clients, trial.Repeat, trial.Throughput, metrics)
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO peak_throughput_results
				(run_id, tool, provider, high_availability, warehouses, scale, rampup_seconds,
				 duration_seconds, build_seconds, min_clients, max_clients, threshold, peak_clients,
				 peak_throughput, saturation_clients, decline_clients, trials, drift)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
			 ON CONFLICT (run_id) DO NOTHING`,
			runID, result.BenchmarkTool, result.Provider, result.HighAvailability, result.Warehouses, result.Scale,
			result.RampUpSeconds, result.DurationSeconds, result.BuildSeconds, result.MinClients,
			result.MaxClients, result.Threshold, result.PeakClients, result.PeakThroughput,
			result.SaturationClients, result.DeclineClients, result.Trials, result.Drift,
		)
		return err
	})
	if err != nil {
		return fmt.Errorf("SavePeakThroughput: %w", err)
	}
	return nil
}
