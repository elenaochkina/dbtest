package state

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PgbenchRow is one measured pgbench run at one client count.
type PgbenchRow struct {
	Provider           string
	HighAvailability   bool
	Workload           string
	WorkloadVariables  map[string]int
	WorkloadHash       string // empty for tpcb-like
	Repetition         int
	Clients            int
	RampUpSeconds      int
	DurationSeconds    int
	BuildSeconds       float64
	TPS                float64
	FailedTransactions int64
	LatencyP95Ms       float64
	Select1P95Ms       *float64
	Metrics            map[string]float64 //contains more properties than PgbecnhRow, for example tps_noise, threads and etc
}

// SavePgbenchResult writes one run. A repeated insert for the same repetition
// and client count is a no-op.
func SavePgbenchResult(ctx context.Context, pool *pgxpool.Pool, runID uuid.UUID, row PgbenchRow) error {
	if row.WorkloadVariables == nil {
		row.WorkloadVariables = map[string]int{}
	}
	variables, err := json.Marshal(row.WorkloadVariables)
	if err != nil {
		return fmt.Errorf("SavePgbenchResult: encode variables: %w", err)
	}
	metrics, err := json.Marshal(row.Metrics)
	if err != nil {
		return fmt.Errorf("SavePgbenchResult: encode metrics: %w", err)
	}
	_, err = pool.Exec(ctx,
		`INSERT INTO pgbench_results
			(run_id, provider, high_availability, workload, workload_variables, workload_hash, repetition, clients,
			 rampup_seconds, duration_seconds, build_seconds, tps, failed_transactions, latency_p95_ms, select1_p95_ms, metrics)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		 ON CONFLICT (run_id, repetition, clients) DO NOTHING`,
		runID, row.Provider, row.HighAvailability, row.Workload, variables, row.WorkloadHash, row.Repetition, row.Clients,
		row.RampUpSeconds, row.DurationSeconds, row.BuildSeconds, row.TPS, row.FailedTransactions, row.LatencyP95Ms, row.Select1P95Ms, metrics,
	)
	if err != nil {
		return fmt.Errorf("SavePgbenchResult: %w", err)
	}
	return nil
}
