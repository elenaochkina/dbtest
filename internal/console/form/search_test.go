package form

import (
	"reflect"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startSearchWithKeys opens the search form from the workflow list, presses
// keys, and returns the configs started and the resulting form.
func startSearchWithKeys(t *testing.T, keys ...string) ([]workflows.SearchWorkflowConfig, Form) {
	t.Helper()
	current, _ := press(Choose(), "down", "down", "enter")
	current, returned := press(current, keys...)
	var started []workflows.SearchWorkflowConfig
	for _, workflow := range returned {
		started = append(started, workflow.Config.(workflows.SearchWorkflowConfig))
	}
	return started, current
}

// searchFormOf returns the open form, which must be the search form.
func searchFormOf(t *testing.T, current Form) form[workflows.SearchWorkflowConfig] {
	t.Helper()
	open, ok := current.(form[workflows.SearchWorkflowConfig])
	if !ok {
		t.Fatalf("form = %T, want the search form", current)
	}
	return open
}

func TestSearchFormStartsDefaults(t *testing.T) {
	// cloud, database service, tool, scale, min clients, max clients, max trials,
	// warm-up, duration, build timeout, size, confirm
	started, _ := startSearchWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || !reflect.DeepEqual(started[0], defaultSearch()) {
		t.Fatalf("started %+v, want %+v", started, defaultSearch())
	}
}

func TestSearchFormHammerDBAsksWarehouses(t *testing.T) {
	_, current := startSearchWithKeys(t, "enter", "enter", "down", "enter")
	if f := searchFormOf(t, current); f.step != "warehouses" || f.cfg.Tool != "hammerdb" {
		t.Fatalf("step %q tool %q, want warehouses and hammerdb", f.step, f.cfg.Tool)
	}
	current, _ = press(current, "enter")
	if f := searchFormOf(t, current); f.step != "min clients" {
		t.Fatalf("step = %q, want min clients after warehouses", f.step)
	}
}

func TestSearchFormRejectsInvalidLimits(t *testing.T) {
	_, current := startSearchWithKeys(t, "enter", "enter", "enter", "enter", "6", "0", "0", "enter")
	if f := searchFormOf(t, current); f.step != "min clients" || f.err == nil || f.cfg.Search.MinClients != 1 {
		t.Fatalf("step %q err %v min clients %d, want min clients with an error and 1 kept", f.step, f.err, f.cfg.Search.MinClients)
	}
}

func TestSearchFormCustomizesLimits(t *testing.T) {
	started, _ := startSearchWithKeys(t,
		"enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", // through build timeout
		"down", "enter", // customize
		"enter", "enter", "enter", // vCPU, memory, disk
		"8", "enter", // resolution
		"0", ".", "0", "5", "enter", // tolerance
		"enter", // threshold
		"enter", // confirm
	)
	want := defaultSearch()
	want.Search.Resolution, want.Search.Tolerance = 8, 0.05
	if len(started) != 1 || !reflect.DeepEqual(started[0], want) {
		t.Fatalf("started %+v, want %+v", started, want)
	}
}

func TestSearchFormConfirmShowsChoices(t *testing.T) {
	_, current := startSearchWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter")
	summary := strings.Join(current.Lines(), "\n")
	for _, want := range []string{"tool               pgbench", "scale              200", "min clients        1",
		"max clients        512", "max trials         16", "tolerance          0.03", "threshold          0.95"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary has no %q:\n%s", want, summary)
		}
	}
	if strings.Contains(summary, "warehouses") {
		t.Errorf("summary shows warehouses for pgbench:\n%s", summary)
	}
}
