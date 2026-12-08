// Command bench builds a workload's tables, runs it once, or searches for the
// client count with the most throughput:
//
//	bench init   -dsn … -workload pgbench -scale 200
//	bench init   -dsn … -workload pgbench -pgbench-workload local/shop -var customers=1000000
//	bench run    -dsn … -workload tpcc -warehouses 32 -clients 16
//	bench search -dsn … -tool pgbench -pgbench-workload tpcb_wide -min-clients 8 -max-clients 128
//
// It prints the result as a single JSON line.
package main

import (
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

	"github.com/elenaochkina/dbtest/hammerdb"
	"github.com/elenaochkina/dbtest/pgbench"
)

// result is the contract between bench and the harness. Metrics comes from the
// tool's Result.Metrics().
type result struct {
	Workload string `json:"workload"`
	// WorkloadHash identifies a pgbench workload folder's files, and
	// WorkloadVariables are the variables it ran with.
	WorkloadHash      string             `json:"workload_hash,omitempty"`
	WorkloadVariables map[string]int     `json:"workload_variables,omitempty"`
	Phase             string             `json:"phase"` // "init" or "run"
	Metrics           map[string]float64 `json:"metrics,omitempty"`
	ElapsedS          float64            `json:"elapsed_s"`
	Aborted           bool               `json:"aborted"`
	Error             string             `json:"error,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "init":
		bench(os.Args[2:], true)
	case "run":
		bench(os.Args[2:], false)
	case "search":
		runSearch(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: bench init|run|search [flags]")
	os.Exit(2)
}

// bench builds the workload's tables when initOnly is set, and runs it once
func bench(args []string, initOnly bool) {
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	dsn := flags.String("dsn", "", "target database DSN (required)")
	name := flags.String("workload", "pgbench", "workload name (pgbench, tpcc)")
	scale := flags.Int("scale", 1, "pgbench scale factor, for tpcb-like")
	pgbenchWorkload := flags.String("pgbench-workload", "tpcb-like", "pgbench workload: tpcb-like or a folder under pgbench/workloads")
	vars := workloadVariables{}
	flags.Var(vars, "var", "pgbench workload variable name=value; repeatable")
	clients := flags.Int("clients", 4, "client count (pgbench clients, tpcc virtual users)")
	duration := flags.Duration("duration", 30*time.Second, "how long the measured phase runs")
	rampUp := flags.Duration("rampup", 2*time.Minute, "unmeasured phase before the measured one (tpcc ramp-up, pgbench warm-up)")
	warehouses := flags.Int("warehouses", 5, "number of tpcc warehouses")
	maintenance := flags.Bool("maintenance", true, "for a pgbench run, restore the starting data, then VACUUM ANALYZE and CHECKPOINT, before measuring")
	flags.Parse(args)

	if *dsn == "" {
		slog.Error("-dsn is required")
		os.Exit(2)
	}

	// SIGTERM is how a container is asked to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		res result
		err error
	)
	switch *name {
	case "pgbench":
		res, err = runPgbench(ctx, *dsn, initOnly, *maintenance, *pgbenchWorkload, pgbenchVariables(*pgbenchWorkload, *scale, vars), pgbench.Config{
			Clients:  *clients,
			WarmUp:   *rampUp,
			Duration: *duration,
		})
	case "tpcc":
		res, err = runTPCC(ctx, *dsn, initOnly, hammerdb.Config{
			Warehouses: *warehouses,
			Clients:    *clients,
			RampUp:     *rampUp,
			Duration:   *duration,
		})
	default:
		res = result{Workload: *name}
		err = fmt.Errorf("unknown workload %q; want pgbench or tpcc", *name)
	}
	// The result line is printed on every path, including failure.
	if err != nil {
		res.Aborted = true
		res.Error = err.Error()
	}
	emit(res)
	if err != nil {
		slog.Error("workload failed", "workload", *name, "error", err)
		os.Exit(1)
	}
}

// runPgbench builds the named pgbench workload's tables, or runs it once,
// after maintenance when it is set.
func runPgbench(ctx context.Context, dsn string, initOnly, maintenance bool, name string, overrides map[string]int, cfg pgbench.Config) (res result, err error) {
	res = result{Workload: "pgbench", Phase: "run"}
	if initOnly {
		res.Phase = "init"
	}

	start := time.Now()
	defer func() { res.ElapsedS = time.Since(start).Seconds() }()

	if cfg.Workload, err = pgbench.LoadWorkload(name, overrides); err != nil {
		return res, err
	}
	res.WorkloadHash = cfg.Workload.Hash
	res.WorkloadVariables = cfg.Workload.Variables
	if initOnly {
		return res, pgbench.Initialize(ctx, dsn, cfg.Workload)
	}
	baseline, err := hammerdb.RoundTrip(ctx, dsn)
	if err != nil {
		return res, fmt.Errorf("select 1 baseline: %w", err)
	}
	maintenanceSeconds := 0.0
	if maintenance {
		maintenanceStart := time.Now()
		if _, err := pgbench.Maintain(ctx, dsn, cfg.Workload); err != nil {
			return res, fmt.Errorf("maintenance: %w", err)
		}
		maintenanceSeconds = time.Since(maintenanceStart).Seconds()
	}
	out, err := pgbench.Run(ctx, dsn, cfg, nil)
	if err != nil {
		return res, err
	}
	res.Metrics = out.Metrics()
	maps.Copy(res.Metrics, baseline)
	if maintenance {
		res.Metrics["maintenance_s"] = maintenanceSeconds
	}
	return res, nil
}

// runTPCC builds the TPROC-C schema, or runs the timed driver, with HammerDB.
func runTPCC(ctx context.Context, dsn string, initOnly bool, cfg hammerdb.Config) (res result, err error) {
	res = result{Workload: "tpcc", Phase: "run"}
	if initOnly {
		res.Phase = "init"
	}

	start := time.Now()
	defer func() { res.ElapsedS = time.Since(start).Seconds() }()

	if initOnly {
		return res, hammerdb.Initialize(ctx, dsn, cfg)
	}
	baseline, err := hammerdb.RoundTrip(ctx, dsn)
	if err != nil {
		return res, fmt.Errorf("select 1 baseline: %w", err)
	}
	out, err := hammerdb.Run(ctx, dsn, cfg)
	if err != nil {
		return res, err
	}
	res.Metrics = out.Metrics()
	maps.Copy(res.Metrics, baseline)
	return res, nil
}

// emit writes v to stdout as one JSON line.
// Every log line bench writes goes to stderr, where it cannot corrupt the result.
func emit(v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		slog.Error("marshal result", "error", err)
		return
	}
	fmt.Println(string(payload))
}
