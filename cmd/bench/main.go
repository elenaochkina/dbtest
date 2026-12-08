// Command bench runs one workload against a database and prints the result as a
// single JSON line.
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

	"github.com/elenaochkina/dbtest/benchmark/hammerdb"
	"github.com/elenaochkina/dbtest/benchmark/pgbench"
)

// result is the contract between bench and the harness. Metrics comes from the
// tool's Result.Metrics().
type result struct {
	Workload string             `json:"workload"`
	Phase    string             `json:"phase"` // "init" or "run"
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	ElapsedS float64            `json:"elapsed_s"`
	Aborted  bool               `json:"aborted"`
	Error    string             `json:"error,omitempty"`
}

func main() {
	dsn := flag.String("dsn", "", "target database DSN (required)")
	name := flag.String("workload", "pgbench", "workload name (pgbench, tpcc)")
	initOnly := flag.Bool("init", false, "run only the workload's setup phase, then exit")
	scale := flag.Int("scale", 1, "pgbench scale factor")
	clients := flag.Int("clients", 4, "client count (pgbench clients, tpcc virtual users)")
	duration := flag.Duration("duration", 30*time.Second, "how long the measured phase runs")
	rampUp := flag.Duration("rampup", 2*time.Minute, "unmeasured phase before the measured one (tpcc ramp-up, pgbench warm-up)")
	warehouses := flag.Int("warehouses", 5, "number of tpcc warehouses")
	flag.Parse()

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
		res, err = runPgbench(ctx, *dsn, *initOnly, pgbench.Config{
			ScaleFactor: *scale,
			Clients:     *clients,
			WarmUp:      *rampUp,
			Duration:    *duration,
		})
	case "tpcc":
		res, err = runTPCC(ctx, *dsn, *initOnly, hammerdb.Config{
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

// runPgbench creates the pgbench tables, or runs the built-in TPC-B-like script.
func runPgbench(ctx context.Context, dsn string, initOnly bool, cfg pgbench.Config) (res result, err error) {
	res = result{Workload: "pgbench", Phase: "run"}
	if initOnly {
		res.Phase = "init"
	}

	start := time.Now()
	defer func() { res.ElapsedS = time.Since(start).Seconds() }()

	if initOnly {
		return res, pgbench.Initialize(ctx, dsn, cfg)
	}
	out, err := pgbench.Run(ctx, dsn, cfg, nil)
	if err != nil {
		return res, err
	}
	res.Metrics = out.Metrics()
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

// emit writes the result to stdout
// Every log line bench writes goes to stderr, where it cannot corrupt the result.
func emit(res result) {
	payload, err := json.Marshal(res)
	if err != nil {
		slog.Error("marshal result", "error", err)
		return
	}
	fmt.Println(string(payload))
}
