package pgbench

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestWorkloadsOnPostgres builds, resets and runs tpcb-like and a small
// tpcb_wide against the database at DSN.
func TestWorkloadsOnPostgres(t *testing.T) {
	dsn := os.Getenv("DSN")
	if dsn == "" {
		t.Skip("DSN not set")
	}
	ctx := context.Background()
	for _, test := range []struct {
		name      string
		overrides map[string]int
		branches  int
	}{
		{"tpcb-like", map[string]int{"scale": 2}, 2},
		{"tpcb_wide", map[string]int{"accounts": 200000, "branches": 50, "tellers": 500}, 50},
	} {
		workload, err := LoadWorkload(test.name, test.overrides)
		if err != nil {
			t.Fatal(err)
		}
		if err := Initialize(ctx, dsn, workload); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if _, err := Maintain(ctx, dsn, workload); err != nil {
			t.Fatalf("%s: maintain: %v", test.name, err)
		}
		result, err := Run(ctx, dsn, Config{Workload: workload, Clients: 4, Duration: 10 * time.Second}, nil)
		if err != nil {
			t.Fatalf("%s: run: %v", test.name, err)
		}
		if result.TPS <= 0 {
			t.Fatalf("%s: TPS %v, want above 0", test.name, result.TPS)
		}

		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		var branches, history int
		err = conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM pgbench_branches), (SELECT count(*) FROM pgbench_history)").Scan(&branches, &history)
		conn.Close(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if branches != test.branches || history == 0 {
			t.Fatalf("%s: %d branches and %d history rows, want %d branches and some history", test.name, branches, history, test.branches)
		}
	}
}
