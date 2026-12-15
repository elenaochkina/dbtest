package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elenaochkina/dbtest/benchmark/pgbench"
)

// workloadVariables is a repeatable -var name=value flag:
type workloadVariables map[string]int

func (v workloadVariables) String() string {
	var pairs []string
	for _, name := range slices.Sorted(maps.Keys(v)) {
		pairs = append(pairs, fmt.Sprintf("%s=%d", name, v[name]))
	}
	return strings.Join(pairs, ",")
}

func (v workloadVariables) Set(text string) error {
	name, value, ok := strings.Cut(text, "=")
	if !ok || name == "" {
		return fmt.Errorf("want name=value, got %q", text)
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("variable %s: %w", name, err)
	}
	v[name] = number
	return nil
}

// pgbenchVariables returns the values that overwrite the workload's default variables.
func pgbenchVariables(workload string, scale int, vars workloadVariables) map[string]int {
	overrides := maps.Clone(vars)
	if _, ok := overrides["scale"]; workload == "tpcb-like" && !ok {
		overrides["scale"] = scale
	}
	return overrides
}

// newPgbench returns the benchmarkTool that is used to run a pgbench workload at dsn.
// The workload's tables must already exist.
func newPgbench(dsn, name string, overrides map[string]int) benchmarkTool {
	var workload pgbench.Workload
	return benchmarkTool{
		workload:         name,
		throughputMetric: "tps",
		minClients:       1,
		maxClients:       256,
		rampUp:           30 * time.Second,
		duration:         2 * time.Minute,
		prepare: func(ctx context.Context) error {
			var err error
			workload, err = pgbench.LoadWorkload(name, overrides)
			return err
		},
		reset: func(ctx context.Context) (bool, error) {
			return pgbench.Reset(ctx, dsn, workload)
		},
		run: func(ctx context.Context, clients int, rampUp, duration time.Duration) (map[string]float64, error) {
			out, err := pgbench.Run(ctx, dsn, pgbench.Config{Workload: workload, Clients: clients, WarmUp: rampUp, Duration: duration}, nil)
			if err != nil {
				return nil, err
			}
			return out.Metrics(), nil
		},
	}
}
