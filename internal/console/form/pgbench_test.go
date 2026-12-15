package form

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startPgbenchWithKeys opens the pgbench form from the workflow list,
// presses keys, and returns the configs started and the resulting form.
func startPgbenchWithKeys(t *testing.T, keys ...string) ([]workflows.PgbenchWorkflowConfig, Form) {
	t.Helper()
	current, _ := press(Choose(), "down", "enter")
	current, returned := press(current, keys...)
	var started []workflows.PgbenchWorkflowConfig
	for _, workflow := range returned {
		started = append(started, workflow.Config.(workflows.PgbenchWorkflowConfig))
	}
	return started, current
}

// pgbenchFormOf returns the open form, which must be the pgbench form.
func pgbenchFormOf(t *testing.T, current Form) form[workflows.PgbenchWorkflowConfig] {
	t.Helper()
	open, ok := current.(form[workflows.PgbenchWorkflowConfig])
	if !ok {
		t.Fatalf("form = %T, want the pgbench form", current)
	}
	return open
}

func TestPgbenchFormStartsDefaults(t *testing.T) {
	// cloud, database service, workload, scale, clients, repetitions, warm-up,
	// duration, build timeout, size, confirm
	started, _ := startPgbenchWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || !reflect.DeepEqual(started[0], defaultPgbench()) {
		t.Fatalf("started %+v, want %+v", started, defaultPgbench())
	}
}

func TestPgbenchFormAsksWorkloadVariables(t *testing.T) {
	_, current := startPgbenchWithKeys(t, "enter", "enter", "down", "enter")
	if f := pgbenchFormOf(t, current); f.step != "workload accounts" {
		t.Fatalf("step = %q, want workload accounts", f.step)
	}
	current, _ = press(current, "1", "0", "0", "0", "enter", "enter", "enter")
	f := pgbenchFormOf(t, current)
	want := map[string]int{"accounts": 1000, "branches": 5000, "tellers": 50000}
	if f.step != "clients" || f.cfg.Workload != "tpcb_wide" || !maps.Equal(f.cfg.WorkloadVariables, want) {
		t.Fatalf("step %q workload %q variables %v, want clients, tpcb_wide and %v", f.step, f.cfg.Workload, f.cfg.WorkloadVariables, want)
	}
}

func TestPgbenchFormKeepsVariablesOfTheSameWorkload(t *testing.T) {
	_, current := startPgbenchWithKeys(t, "enter", "enter", "down", "enter", "1", "0", "0", "0", "enter", "esc", "esc", "enter")
	if f := pgbenchFormOf(t, current); f.step != "workload accounts" || f.cfg.WorkloadVariables["accounts"] != 1000 {
		t.Fatalf("step %q accounts %d, want workload accounts and 1000", f.step, f.cfg.WorkloadVariables["accounts"])
	}
	current, _ = press(current, "esc", "up", "enter")
	if f := pgbenchFormOf(t, current); f.cfg.Workload != "tpcb-like" || !maps.Equal(f.cfg.WorkloadVariables, map[string]int{"scale": 1}) {
		t.Fatalf("workload %q variables %v, want tpcb-like with its default scale", f.cfg.Workload, f.cfg.WorkloadVariables)
	}
}

func TestPgbenchFormRejectsVariableBelowOne(t *testing.T) {
	_, current := startPgbenchWithKeys(t, "enter", "enter", "enter", "0", "enter")
	if f := pgbenchFormOf(t, current); f.step != "workload scale" || f.err == nil {
		t.Fatalf("step = %q, err = %v, want workload scale with an error", f.step, f.err)
	}
}

func TestPgbenchFormConfirmShowsChoices(t *testing.T) {
	_, current := startPgbenchWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter")
	summary := strings.Join(current.Lines(), "\n")
	for _, want := range []string{"workload           tpcb-like", "  scale            200",
		"clients            8,32,128,256,512", "warm-up            30s", "duration           10m", "build timeout      1h"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary has no %q:\n%s", want, summary)
		}
	}
}
