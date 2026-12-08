package workflows

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/elenaochkina/dbtest/harness"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/activities"
	"github.com/stretchr/testify/mock"
)

var pgbenchConfig = PgbenchWorkflowConfig{
	Cloud:             provider.CloudName("local"),
	Provider:          provider.Docker,
	Workload:          "local/dbos_queue",
	WorkloadVariables: map[string]int{"batch": 50},
	Clients:           []int{8, 32, 128},
	Repetitions:       2,
	RampUp:            30 * time.Second,
	Duration:          time.Minute,
	BuildTimeout:      time.Hour,
}

func TestPgbenchWorkflowRunsEveryClientCount(t *testing.T) {
	env := databaseEnv(activities.ResolvedRunner{Name: harness.Docker})
	var started []activities.BenchContainerInput
	env.OnActivity("StartBench", mock.Anything, mock.Anything).Return(
		func(_ context.Context, input activities.BenchContainerInput) (harness.Handle, error) {
			started = append(started, input)
			return harness.Handle{ID: "c1", SelfExits: true}, nil
		})
	env.OnActivity("WaitForBenchResult", mock.Anything, mock.Anything).Return(activities.BenchResult{
		WorkloadHash: "abc", WorkloadVariables: map[string]int{"batch": 50, "claimed": 1, "next": 2},
		Metrics: map[string]float64{"tps": 5000, "latency_p95_ms": 3},
	}, nil)
	type saved struct{ repetition, clients int }
	var rows []saved
	env.OnActivity("SavePgbenchResult", mock.Anything, mock.Anything).Return(
		func(_ context.Context, input activities.SavePgbenchInput) error {
			rows = append(rows, saved{input.Repetition, input.Bench.Clients})
			if input.Bench.PgbenchWorkload != "local/dbos_queue" || input.Run.WorkloadVariables["next"] != 2 || input.Run.WorkloadHash != "abc" {
				t.Errorf("saved input = %+v", input)
			}
			return nil
		})

	env.ExecuteWorkflow(PgbenchWorkflow, pgbenchConfig)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	want := []saved{{1, 8}, {1, 32}, {1, 128}, {2, 8}, {2, 32}, {2, 128}}
	if !slices.Equal(rows, want) {
		t.Errorf("saved runs = %v, want %v", rows, want)
	}
	if len(started) != 7 || !started[0].Init || started[1].Init || started[0].Workload != "pgbench" {
		t.Errorf("started %d containers, first %+v", len(started), started[0])
	}
	env.AssertCalled(t, "Deprovision", mock.Anything, mock.Anything)
}

func TestPgbenchWorkflowStopsBenchOnFailedWait(t *testing.T) {
	env := benchEnv(t)
	env.OnActivity("WaitForBenchResult", mock.Anything, mock.Anything).Return(activities.BenchResult{}, errors.New("bench failed"))
	env.OnActivity("StopBench", mock.Anything, mock.Anything).Return(nil)

	env.ExecuteWorkflow(PgbenchWorkflow, pgbenchConfig)
	if env.GetWorkflowError() == nil {
		t.Fatal("workflow succeeded with a failed bench")
	}
	env.AssertCalled(t, "StopBench", mock.Anything, mock.Anything)
	env.AssertCalled(t, "Deprovision", mock.Anything, mock.Anything)
}

func TestPgbenchWorkflowRejectsConfig(t *testing.T) {
	for name, change := range map[string]func(*PgbenchWorkflowConfig){
		"no workload":    func(c *PgbenchWorkflowConfig) { c.Workload = "" },
		"no clients":     func(c *PgbenchWorkflowConfig) { c.Clients = nil },
		"zero clients":   func(c *PgbenchWorkflowConfig) { c.Clients = []int{8, 0} },
		"no repetitions": func(c *PgbenchWorkflowConfig) { c.Repetitions = 0 },
		"short":          func(c *PgbenchWorkflowConfig) { c.Duration = 30 * time.Second },
		"build timeout":  func(c *PgbenchWorkflowConfig) { c.BuildTimeout = 0 },
	} {
		env := benchEnv(t)
		cfg := pgbenchConfig
		change(&cfg)
		env.ExecuteWorkflow(PgbenchWorkflow, cfg)
		if env.GetWorkflowError() == nil {
			t.Errorf("%s: workflow accepted %+v", name, cfg)
		}
		env.AssertNotCalled(t, "Provision", mock.Anything, mock.Anything)
	}
}
