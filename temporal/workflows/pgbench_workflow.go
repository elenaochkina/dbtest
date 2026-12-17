package workflows

import (
	"fmt"
	"time"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/activities"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// PgbenchWorkflowConfig configures a PgbenchWorkflow run.
type PgbenchWorkflowConfig struct {
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Request  provider.ProvisionRequest
	// Workload is tpcb-like or a folder under benchmark/pgbench/workloads, such as
	// local/dbos_queue. WorkloadVariables override its variables.
	Workload          string
	WorkloadVariables map[string]int
	// Clients lists the client counts of one repetition, run in this order.
	Clients      []int
	Repetitions  int
	RampUp       time.Duration
	Duration     time.Duration // the measured part of each run
	BuildTimeout time.Duration
}

// PgbenchWorkflow measures a pgbench workload at fixed client counts. It builds
// the tables once, then runs every client count in order cfg.Repetitions
// times, each after a reset, and records one row per run.
func PgbenchWorkflow(ctx workflow.Context, cfg PgbenchWorkflowConfig) error {
	valid := cfg.Workload != "" && len(cfg.Clients) > 0 && cfg.Repetitions >= 1 &&
		cfg.Duration >= time.Minute && cfg.BuildTimeout > 0
	for _, clients := range cfg.Clients {
		valid = valid && clients >= 1
	}
	if !valid {
		return temporal.NewNonRetryableApplicationError(
			"pgbench needs a workload, client counts of at least 1, repetitions of at least 1, a duration of at least 1 minute, and a build timeout",
			"InvalidConfig", nil)
	}
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions)
	var (
		runs *activities.StateDBActivities
		harn *activities.HarnessActivities
	)
	return withDatabase(ctx, "pgbench", cfg.Cloud, cfg.Provider, cfg.Request, cfg.Repetitions, func(db database) error {
		bench := activities.BenchContainerInput{
			Cloud:             cfg.Cloud,
			Runner:            db.runner.Name,
			Image:             db.runner.Images.Bench,
			DSN:               db.cluster.PrivateConnInfo.URL(db.cluster.Password),
			Workload:          "pgbench",
			PgbenchWorkload:   cfg.Workload,
			WorkloadVariables: cfg.WorkloadVariables,
			RampUp:            cfg.RampUp,
			Duration:          cfg.Duration,
		}

		build := bench
		build.Init = true
		build.Name = "dbtest-pgbench-build-" + db.runID.String()
		built, err := runBench(ctx, harn, build, cfg.BuildTimeout)
		if err != nil {
			return err
		}

		for repetition := 1; repetition <= cfg.Repetitions; repetition++ {
			for _, clients := range cfg.Clients {
				run := bench
				run.Clients = clients
				run.Name = fmt.Sprintf("dbtest-pgbench-run-%d-%d-%s", repetition, clients, db.runID)
				result, err := runBench(ctx, harn, run, cfg.RampUp+cfg.Duration+15*time.Minute)
				if err != nil {
					return err
				}
				if err = workflow.ExecuteActivity(ctx, runs.SavePgbenchResult, activities.SavePgbenchInput{
					RunID:            db.runID,
					Provider:         cfg.Provider,
					HighAvailability: cfg.Request.HighAvailability,
					Repetition:       repetition,
					Bench:            run,
					Build:            built,
					Run:              result,
				}).Get(ctx, nil); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
