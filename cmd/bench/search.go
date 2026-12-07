package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/elenaochkina/dbtest/experiment/search"
	"github.com/elenaochkina/dbtest/hammerdb"
)

type benchmarkTool struct {
	workload   string
	throughput string // the trial metric the search maximizes
	minClients int
	maxClients int
	rampUp     time.Duration
	duration   time.Duration
	// prepare, when set, runs once before the first trial.
	prepare func(ctx context.Context) error
	// maintain runs before each trial and reports whether CHECKPOINT ran.
	maintain func(ctx context.Context) (bool, error)
	run      func(ctx context.Context, clients int, rampUp, duration time.Duration) (map[string]float64, error)
}

type searchTrial struct {
	Clients int `json:"clients"`
	// Repeat marks the final drift run of a client count already tried.
	Repeat   bool               `json:"repeat,omitempty"`
	Metrics  map[string]float64 `json:"metrics"`
	ElapsedS float64            `json:"elapsed_s"`
}

// searchResult is the final line, the contract between search and the harness.
type searchResult struct {
	Workload string             `json:"workload"`
	Phase    string             `json:"phase"`
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	Trials   []searchTrial      `json:"trials"`
	ElapsedS float64            `json:"elapsed_s"`
	Aborted  bool               `json:"aborted"`
	Error    string             `json:"error,omitempty"`
}

// runSearch finds the client count with the most throughput on tables that
// bench init built. It cleans the database before each run and prints one JSON
// line per run, then the result.
func runSearch(args []string) {
	flags := flag.NewFlagSet("search", flag.ExitOnError)
	dsn := flags.String("dsn", "", "target database DSN (required)")
	toolName := flags.String("tool", "hammerdb", "benchmark tool: hammerdb or pgbench")
	warehouses := flags.Int("warehouses", 32, "warehouses in the built schema, for hammerdb")
	scale := flags.Int("scale", 1, "scale factor of the built tables, for pgbench tpcb-like")
	pgbenchWorkload := flags.String("pgbench-workload", "tpcb-like", "pgbench workload: tpcb-like or a folder under pgbench/workloads")
	vars := workloadVariables{}
	flags.Var(vars, "var", "pgbench workload variable name=value; repeatable")
	minClients := flags.Int("min-clients", 0, "fewest clients to try (default 8 for hammerdb, 1 for pgbench)")
	maxClients := flags.Int("max-clients", 0, "most clients to try (default 128 for hammerdb, 256 for pgbench)")
	resolution := flags.Int("resolution", 4, "client gap at which a bisection stops")
	maxTrials := flags.Int("max-trials", 12, "most timed runs, not counting the drift run")
	tolerance := flags.Float64("tolerance", 0.03, "throughput fraction within which two runs count as equal")
	threshold := flags.Float64("threshold", 0.95, "fraction of peak throughput that marks saturation and decline")
	rampUp := flags.Duration("rampup", 0, "warm-up before each measured run (default 1m for hammerdb, 30s for pgbench)")
	duration := flags.Duration("duration", 0, "measured part of each run (default 3m for hammerdb, 2m for pgbench)")
	maintenance := flags.Bool("maintenance", true, "delete rows added by earlier runs, then VACUUM ANALYZE and CHECKPOINT, before each run")
	flags.Parse(args)

	if *dsn == "" {
		slog.Error("-dsn is required")
		os.Exit(2)
	}
	var benchmark benchmarkTool
	switch *toolName {
	case "hammerdb":
		benchmark = newHammerDB(*dsn, *warehouses)
	case "pgbench":
		benchmark = newPgbench(*dsn, *pgbenchWorkload, pgbenchVariables(*pgbenchWorkload, *scale, vars))
	default:
		slog.Error("-tool must be hammerdb or pgbench", "tool", *toolName)
		os.Exit(2)
	}
	*rampUp = cmp.Or(*rampUp, benchmark.rampUp)
	*duration = cmp.Or(*duration, benchmark.duration)

	// SIGTERM is how a container is asked to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := search.Config{
		MinClients: cmp.Or(*minClients, benchmark.minClients),
		MaxClients: cmp.Or(*maxClients, benchmark.maxClients),
		Resolution: *resolution,
		MaxTrials:  *maxTrials,
		Tolerance:  *tolerance,
		Threshold:  *threshold,
	}
	start := time.Now()
	res := searchResult{Workload: benchmark.workload, Phase: "search"}
	baseline, err := hammerdb.RoundTrip(ctx, *dsn)
	if err != nil {
		res.Aborted = true
		res.Error = fmt.Sprintf("select 1 baseline: %v", err)
		emit(res)
		slog.Error("baseline failed", "error", err)
		os.Exit(1)
	}
	if benchmark.prepare != nil {
		if err := benchmark.prepare(ctx); err != nil {
			res.Aborted = true
			res.Error = err.Error()
			emit(res)
			slog.Error("prepare failed", "error", err)
			os.Exit(1)
		}
	}
	found, err := search.Run(ctx, cfg, func(ctx context.Context, clients int) (float64, error) {
		maintenanceSeconds := 0.0
		if *maintenance {
			maintenanceStart := time.Now()
			checkpointed, err := benchmark.maintain(ctx)
			if err != nil {
				return 0, fmt.Errorf("maintenance before %d clients: %w", clients, err)
			}
			maintenanceSeconds = time.Since(maintenanceStart).Seconds()
			slog.Info("maintenance done", "clients", clients, "seconds", maintenanceSeconds, "checkpoint", checkpointed)
		}
		runStart := time.Now()
		metrics, err := benchmark.run(ctx, clients, *rampUp, *duration)
		if err != nil {
			return 0, fmt.Errorf("%d clients: %w", clients, err)
		}
		current := searchTrial{Clients: clients, Metrics: metrics, ElapsedS: time.Since(runStart).Seconds()}
		maps.Copy(current.Metrics, baseline)
		if *maintenance {
			current.Metrics["maintenance_s"] = maintenanceSeconds
		}
		for _, earlier := range res.Trials {
			current.Repeat = current.Repeat || earlier.Clients == clients
		}
		res.Trials = append(res.Trials, current)
		emit(struct {
			Workload string `json:"workload"`
			Phase    string `json:"phase"`
			searchTrial
		}{benchmark.workload, "trial", current})
		return metrics[benchmark.throughput], nil
	})
	res.ElapsedS = time.Since(start).Seconds()
	if found.PeakClients > 0 {
		res.Metrics = map[string]float64{
			"peak_clients":                 float64(found.PeakClients),
			"peak_" + benchmark.throughput: found.PeakThroughput,
			"saturation_clients":           float64(found.SaturationClients),
			"decline_clients":              float64(found.DeclineClients),
			"drift":                        found.Drift,
		}
		maps.Copy(res.Metrics, baseline)
	}
	// The result line is printed on every path, including failure.
	if err != nil {
		res.Aborted = true
		res.Error = err.Error()
	}
	emit(res)
	if err != nil {
		slog.Error("search failed", "error", err)
		os.Exit(1)
	}
}
