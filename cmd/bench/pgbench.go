package main

import (
	"context"
	"time"

	"github.com/elenaochkina/dbtest/benchmark/pgbench"
)

// newPgbench returns the tool for pgbench's built-in TPC-B-like script on
// tables of the given scale factor already built at dsn.
func newPgbench(dsn string, scale int) benchmarkTool {
	return benchmarkTool{
		workload:         "tpcb-like",
		throughputMetric: "tps",
		minClients:       1,
		maxClients:       256,
		rampUp:           30 * time.Second,
		duration:         2 * time.Minute,
		reset: func(ctx context.Context) (bool, error) {
			return pgbench.Reset(ctx, dsn)
		},
		run: func(ctx context.Context, clients int, rampUp, duration time.Duration) (map[string]float64, error) {
			out, err := pgbench.Run(ctx, dsn, pgbench.Config{ScaleFactor: scale, Clients: clients, WarmUp: rampUp, Duration: duration}, nil)
			if err != nil {
				return nil, err
			}
			metrics := out.Metrics()
			metrics["scale"] = float64(scale)
			return metrics, nil
		},
	}
}
