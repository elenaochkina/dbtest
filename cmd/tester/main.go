// Command tester finds the client count with the most throughput on a
// database whose schema is already built: HammerDB TPROC-C with -tool
// hammerdb, or pgbench's built-in TPC-B-like script with -tool pgbench.
// Before each timed run it deletes the rows earlier runs added, vacuums and
// analyzes the database and requests a checkpoint. It prints one JSON line
// per timed run and a final JSON line with the search result. A SELECT 1
// round-trip baseline, measured once before the first run, is added to every
// run's metrics.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/elenaochkina/dbtest/benchmark/hammerdb"
	"github.com/elenaochkina/dbtest/benchmark/peakfinder"
)

// benchmarkTool is one benchmark tool's part of the peak search. The client
// and duration fields are its flag defaults.
type benchmarkTool struct {
	workload         string // label of every output line
	throughputMetric string
	minClients       int
	maxClients       int
	rampUp           time.Duration
	duration         time.Duration
	// prepare runs once before the first trial.
	prepare func(ctx context.Context) error
	// reset runs before each trial and reports whether CHECKPOINT ran.
	reset func(ctx context.Context) (bool, error)
	run   func(ctx context.Context, clients int, rampUp, duration time.Duration) (map[string]float64, error)
}

// trial is one timed run in tester's output.
type trial struct {
	Clients int `json:"clients"`
	// Repeat marks the final drift run of a client count already tried.
	Repeat   bool               `json:"repeat,omitempty"`
	Metrics  map[string]float64 `json:"metrics"`
	ElapsedS float64            `json:"elapsed_s"`
}

// result is the final line, the contract between tester and the harness.
type result struct {
	Workload string             `json:"workload"`
	Phase    string             `json:"phase"`
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	Trials   []trial            `json:"trials"`
	ElapsedS float64            `json:"elapsed_s"`
	Aborted  bool               `json:"aborted"`
	Error    string             `json:"error,omitempty"`
}

func main() {
	dsn := flag.String("dsn", "", "target database DSN (required)")
	toolName := flag.String("tool", "hammerdb", "benchmark tool: hammerdb or pgbench")
	warehouses := flag.Int("warehouses", 32, "warehouses in the built schema, for hammerdb")
	minClients := flag.Int("min-clients", 0, "fewest clients to try (default 8 for hammerdb, 1 for pgbench)")
	maxClients := flag.Int("max-clients", 0, "most clients to try (default 128 for hammerdb, 256 for pgbench)")
	resolution := flag.Int("resolution", 4, "client gap at which a bisection stops")
	maxTrials := flag.Int("max-trials", 12, "most timed runs, not counting the drift run")
	tolerance := flag.Float64("tolerance", 0.03, "throughput fraction within which two runs count as equal")
	threshold := flag.Float64("threshold", 0.95, "fraction of peak throughput that marks saturation and decline")
	rampUp := flag.Duration("rampup", 0, "warm-up before each measured run (default 1m for hammerdb, 30s for pgbench)")
	duration := flag.Duration("duration", 0, "measured part of each run (default 3m for hammerdb, 2m for pgbench)")
	reset := flag.Bool("reset", true, "delete rows added by earlier runs, then VACUUM ANALYZE and CHECKPOINT, before each run")
	flag.Parse()

	if *dsn == "" {
		slog.Error("-dsn is required")
		os.Exit(2)
	}
	var benchmark benchmarkTool
	switch *toolName {
	case "hammerdb":
		benchmark = newHammerDB(*dsn, *warehouses)
	case "pgbench":
		benchmark = newPgbench(*dsn)
	default:
		slog.Error("-tool must be hammerdb or pgbench", "tool", *toolName)
		os.Exit(2)
	}
	*rampUp = cmp.Or(*rampUp, benchmark.rampUp)
	*duration = cmp.Or(*duration, benchmark.duration)

	// SIGTERM is how a container is asked to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := peakfinder.Config{
		MinClients: cmp.Or(*minClients, benchmark.minClients),
		MaxClients: cmp.Or(*maxClients, benchmark.maxClients),
		Resolution: *resolution,
		MaxTrials:  *maxTrials,
		Tolerance:  *tolerance,
		Threshold:  *threshold,
	}
	start := time.Now()
	res := result{Workload: benchmark.workload, Phase: "find-peak"}
	baseline, err := hammerdb.RoundTrip(ctx, *dsn)
	if err != nil {
		res.Aborted = true
		res.Error = fmt.Sprintf("select 1 baseline: %v", err)
		emit(res)
		slog.Error("baseline failed", "error", err)
		os.Exit(1)
	}
	if err := benchmark.prepare(ctx); err != nil {
		res.Aborted = true
		res.Error = err.Error()
		emit(res)
		slog.Error("prepare failed", "error", err)
		os.Exit(1)
	}
	found, err := peakfinder.Find(ctx, cfg, func(ctx context.Context, clients int) (float64, error) {
		resetSeconds := 0.0
		if *reset {
			resetStart := time.Now()
			checkpointed, err := benchmark.reset(ctx)
			if err != nil {
				return 0, fmt.Errorf("reset before %d clients: %w", clients, err)
			}
			resetSeconds = time.Since(resetStart).Seconds()
			slog.Info("reset done", "clients", clients, "seconds", resetSeconds, "checkpoint", checkpointed)
		}
		runStart := time.Now()
		metrics, err := benchmark.run(ctx, clients, *rampUp, *duration)
		if err != nil {
			return 0, fmt.Errorf("%d clients: %w", clients, err)
		}
		current := trial{Clients: clients, Metrics: metrics, ElapsedS: time.Since(runStart).Seconds()}
		maps.Copy(current.Metrics, baseline)
		if *reset {
			current.Metrics["reset_s"] = resetSeconds
		}
		for _, earlier := range res.Trials {
			current.Repeat = current.Repeat || earlier.Clients == clients
		}
		res.Trials = append(res.Trials, current)
		emit(struct {
			Workload string `json:"workload"`
			Phase    string `json:"phase"`
			trial
		}{benchmark.workload, "trial", current})
		return metrics[benchmark.throughputMetric], nil
	})
	res.ElapsedS = time.Since(start).Seconds()
	if found.PeakClients > 0 {
		res.Metrics = map[string]float64{
			"peak_clients":                       float64(found.PeakClients),
			"peak_" + benchmark.throughputMetric: found.PeakThroughput,
			"saturation_clients":                 float64(found.SaturationClients),
			"decline_clients":                    float64(found.DeclineClients),
			"drift":                              found.Drift,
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
		slog.Error("peak search failed", "error", err)
		os.Exit(1)
	}
}

// emit writes v to stdout as one JSON line. Logs go to stderr.
func emit(v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		slog.Error("marshal result", "error", err)
		return
	}
	fmt.Println(string(payload))
}
