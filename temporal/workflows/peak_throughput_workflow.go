package workflows

import (
	"time"

	"github.com/elenaochkina/dbtest/benchmark/peakfinder"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/activities"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// PeakThroughputWorkflowConfig configures a peak search with one benchmark tool.
type PeakThroughputWorkflowConfig struct {
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Request  provider.ProvisionRequest
	// BenchmarkTool is hammerdb or pgbench.
	BenchmarkTool string
	// Warehouses sizes the hammerdb schema and Scale the pgbench tables.
	Warehouses int
	Scale      int
	// RampUp and Duration apply to each timed run of the peak search.
	RampUp       time.Duration
	Duration     time.Duration
	PeakFinder   peakfinder.Config
	BuildTimeout time.Duration
}

// PeakThroughputWorkflow finds the client count with the most throughput on one
// database: TPROC-C NOPM with hammerdb, TPC-B-like TPS with pgbench. It builds
// the tool's tables with the bench image, runs the tester image's peak search, and
// records each timed run and the peak search result.
func PeakThroughputWorkflow(ctx workflow.Context, cfg PeakThroughputWorkflowConfig) error {
	if err := cfg.PeakFinder.Validate(); err != nil {
		return temporal.NewNonRetryableApplicationError(err.Error(), "InvalidConfig", nil)
	}
	sized := cfg.BenchmarkTool == "hammerdb" && cfg.Warehouses >= 1 || cfg.BenchmarkTool == "pgbench" && cfg.Scale >= 1
	if !sized || cfg.Duration < time.Minute || cfg.BuildTimeout <= 0 {
		return temporal.NewNonRetryableApplicationError(
			"peak search needs hammerdb with at least 1 warehouse or pgbench with a scale of at least 1, a duration of at least 1 minute, and a build timeout",
			"InvalidConfig", nil)
	}
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions)
	var (
		runs *activities.StateDBActivities
		harn *activities.HarnessActivities
	)
	return withDatabase(ctx, cfg.BenchmarkTool+"-peak-throughput", cfg.Cloud, cfg.Provider, cfg.Request, func(db database) error {
		build := activities.BenchContainerInput{
			Cloud:      cfg.Cloud,
			Runner:     db.runner.Name,
			Image:      db.runner.Images.Bench,
			Name:       "dbtest-" + cfg.BenchmarkTool + "-build-" + db.runID.String(),
			DSN:        db.cluster.PrivateConnInfo.URL(db.cluster.Password),
			Workload:   map[string]string{"hammerdb": "tpcc", "pgbench": "pgbench"}[cfg.BenchmarkTool],
			Init:       true,
			Warehouses: cfg.Warehouses,
			Clients:    cfg.Warehouses,
			Scale:      cfg.Scale,
		}
		built, err := runBench(ctx, harn, build, cfg.BuildTimeout)
		if err != nil {
			return err
		}

		tester := activities.BenchContainerInput{
			Cloud:         cfg.Cloud,
			Runner:        db.runner.Name,
			Image:         db.runner.Images.Tester,
			Name:          "dbtest-" + cfg.BenchmarkTool + "-find-peak-" + db.runID.String(),
			DSN:           build.DSN,
			BenchmarkTool: cfg.BenchmarkTool,
			Warehouses:    cfg.Warehouses,
			Scale:         cfg.Scale,
			RampUp:        cfg.RampUp,
			Duration:      cfg.Duration,
			PeakFinder:    &cfg.PeakFinder,
		}
		// Each run, the final drift run included, takes a reset, ramp-up,
		// duration and the tool's start and stop.
		perRun := cfg.RampUp + cfg.Duration + 8*time.Minute
		timeout := time.Duration(cfg.PeakFinder.MaxTrials+1)*perRun + 15*time.Minute
		result, err := runBench(ctx, harn, tester, timeout)
		if err != nil {
			return err
		}
		if result.Phase != "find-peak" || len(result.Trials) == 0 {
			return temporal.NewNonRetryableApplicationError(
				"tester ended without a peak search result", "BenchFailed", nil)
		}

		return workflow.ExecuteActivity(ctx, runs.SavePeakThroughput, activities.SavePeakThroughputInput{
			RunID:            db.runID,
			Provider:         cfg.Provider,
			HighAvailability: cfg.Request.HighAvailability,
			Bench:            tester,
			Build:            built,
			Result:           result,
		}).Get(ctx, nil)
	})
}
