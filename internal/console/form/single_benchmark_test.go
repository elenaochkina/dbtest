package form

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startSingleBenchmarkWithKeys opens the single benchmark form from the
// benchmark menu, presses keys, and returns the workflows started and the
// resulting form.
func startSingleBenchmarkWithKeys(t *testing.T, keys ...string) ([]service.Workflow, Form) {
	t.Helper()
	current, _ := press(Choose(), "down", "enter", "enter")
	current, started := press(current, keys...)
	return started, current
}

// singleBenchmarkFormOf returns the open form, which must be the single benchmark form.
func singleBenchmarkFormOf(t *testing.T, current Form) form[singleBenchmark] {
	t.Helper()
	open, ok := current.(form[singleBenchmark])
	if !ok {
		t.Fatalf("form = %T, want the single benchmark form", current)
	}
	return open
}

func TestBenchmarkMenuEscapeGoesBackThenCloses(t *testing.T) {
	current, _ := press(Choose(), "down", "enter")
	if current.Title() != "START WORKFLOW › BENCHMARK" {
		t.Fatalf("title = %q, want the benchmark menu", current.Title())
	}
	current, _ = press(current, "enter", "esc")
	if current.Title() != "START WORKFLOW › BENCHMARK" {
		t.Fatalf("title = %q, want the benchmark menu after esc", current.Title())
	}
	current, _ = press(current, "esc")
	if lines := current.Lines(); current.Title() != "START WORKFLOW" || !strings.Contains(lines[1], "> benchmark") {
		t.Fatalf("title %q lines %q, want the start menu on benchmark", current.Title(), lines)
	}
	if current, _ = press(current, "esc"); current != nil {
		t.Fatalf("form still open on %q", current.Title())
	}
}

func TestSingleBenchmarkStartsPgbenchDefaults(t *testing.T) {
	// cloud, database service, tool, workload, scale, clients, repetitions,
	// warm-up, duration, build timeout, size, confirm
	started, _ := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || started[0].Name != "pgbench" || !reflect.DeepEqual(started[0].Config, workflows.DefaultPgbenchConfig()) {
		t.Fatalf("started %+v, want pgbench with %+v", started, workflows.DefaultPgbenchConfig())
	}
}

func TestSingleBenchmarkStartsHammerDBDefaults(t *testing.T) {
	// cloud, database service, tool, warehouses, virtual users, repetitions,
	// warm-up, duration, build timeout, size, confirm
	started, _ := startSingleBenchmarkWithKeys(t, "enter", "enter", "down", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || started[0].Name != "hammerdb" || started[0].Config != workflows.DefaultHammerDBConfig() {
		t.Fatalf("started %+v, want hammerdb with %+v", started, workflows.DefaultHammerDBConfig())
	}
}

func TestSingleBenchmarkCopiesDatabaseIntoTheTool(t *testing.T) {
	// gcp, alloydb, high availability yes, hammerdb, then its defaults
	started, _ := startSingleBenchmarkWithKeys(t, "up", "enter", "enter", "down", "enter", "down", "enter",
		"enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter")
	want := workflows.DefaultHammerDBConfig()
	want.Cloud, want.Provider, want.Request = provider.GCP, provider.AlloyDB, defaultRequest(provider.AlloyDB)
	want.Request.HighAvailability = true
	if len(started) != 1 || started[0].Cloud != provider.GCP || started[0].Config != want {
		t.Fatalf("started %+v, want hammerdb with %+v", started, want)
	}
}

func TestSingleBenchmarkStartsChosenHammerDBLoad(t *testing.T) {
	started, _ := startSingleBenchmarkWithKeys(t, "enter", "enter", "down", "enter",
		"6", "4", "enter", // warehouses
		"3", "2", "enter", // virtual users
		"enter", "enter", "enter", "enter", "enter", "enter")
	want := workflows.DefaultHammerDBConfig()
	want.Warehouses, want.VirtualUsers = 64, 32
	if len(started) != 1 || started[0].Config != want {
		t.Fatalf("started %+v, want %+v", started, want)
	}
}

func TestSingleBenchmarkKeepsEachToolsDefaults(t *testing.T) {
	// pgbench's repetitions become 2; hammerdb keeps its own 3.
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter", "2", "enter")
	current, _ = press(current, "esc", "esc", "esc", "esc", "esc", "down", "enter", "enter", "enter")
	f := singleBenchmarkFormOf(t, current)
	if f.step != "repetitions" || f.cfg.pgbench.Repetitions != 2 || f.current().get(f) != "3" {
		t.Fatalf("step %q pgbench repetitions %d shown %q, want repetitions, 2 and 3", f.step, f.cfg.pgbench.Repetitions, f.current().get(f))
	}
}

func TestSingleBenchmarkAsksWorkloadVariables(t *testing.T) {
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "down", "enter")
	if f := singleBenchmarkFormOf(t, current); f.step != "workload accounts" {
		t.Fatalf("step = %q, want workload accounts", f.step)
	}
	current, _ = press(current, "1", "0", "0", "0", "enter", "enter", "enter")
	f := singleBenchmarkFormOf(t, current)
	want := map[string]int{"accounts": 1000, "branches": 5000, "tellers": 50000}
	if f.step != "clients" || f.cfg.pgbench.Workload != "tpcb_wide" || !maps.Equal(f.cfg.pgbench.WorkloadVariables, want) {
		t.Fatalf("step %q workload %q variables %v, want clients, tpcb_wide and %v", f.step, f.cfg.pgbench.Workload, f.cfg.pgbench.WorkloadVariables, want)
	}
}

func TestSingleBenchmarkKeepsVariablesOfTheSameWorkload(t *testing.T) {
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "down", "enter", "1", "0", "0", "0", "enter", "esc", "esc", "enter")
	if f := singleBenchmarkFormOf(t, current); f.step != "workload accounts" || f.cfg.pgbench.WorkloadVariables["accounts"] != 1000 {
		t.Fatalf("step %q accounts %d, want workload accounts and 1000", f.step, f.cfg.pgbench.WorkloadVariables["accounts"])
	}
	current, _ = press(current, "esc", "up", "enter")
	if f := singleBenchmarkFormOf(t, current); f.cfg.pgbench.Workload != "tpcb-like" || !maps.Equal(f.cfg.pgbench.WorkloadVariables, map[string]int{"scale": 1}) {
		t.Fatalf("workload %q variables %v, want tpcb-like with its default scale", f.cfg.pgbench.Workload, f.cfg.pgbench.WorkloadVariables)
	}
}

func TestSingleBenchmarkRejectsVariableBelowOne(t *testing.T) {
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "enter", "0", "enter")
	if f := singleBenchmarkFormOf(t, current); f.step != "workload scale" || f.err == nil {
		t.Fatalf("step = %q, err = %v, want workload scale with an error", f.step, f.err)
	}
}

func TestSingleBenchmarkConfirmShowsPgbenchChoices(t *testing.T) {
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter")
	summary := strings.Join(current.Lines(), "\n")
	for _, want := range []string{"tool               pgbench", "workload           tpcb-like", "  scale            200",
		"clients            8,32,128,256,512", "repetitions        1", "warm-up            30s", "duration           10m", "build timeout      1h"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary has no %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "warehouses") {
		t.Errorf("summary shows hammerdb's warehouses:\n%s", summary)
	}
}

func TestSingleBenchmarkConfirmShowsHammerDBChoices(t *testing.T) {
	_, current := startSingleBenchmarkWithKeys(t, "enter", "enter", "down", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter")
	summary := strings.Join(current.Lines(), "\n")
	for _, want := range []string{"tool               hammerdb", "warehouses         32", "virtual users      16", "repetitions        3",
		"warm-up            2m", "duration           5m", "build timeout      1h"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary has no %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "workload") || strings.Contains(summary, "clients") {
		t.Errorf("summary shows pgbench's steps:\n%s", summary)
	}
}
