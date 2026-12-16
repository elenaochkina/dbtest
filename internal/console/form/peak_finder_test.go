package form

import (
	"reflect"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startPeakFinderWithKeys opens the peak finder form from the benchmark menu, presses
// keys, and returns the configs started and the resulting form.
func startPeakFinderWithKeys(t *testing.T, keys ...string) ([]workflows.PeakThroughputWorkflowConfig, Form) {
	t.Helper()
	current, _ := press(Choose(), "down", "enter", "down", "enter")
	current, returned := press(current, keys...)
	var started []workflows.PeakThroughputWorkflowConfig
	for _, workflow := range returned {
		started = append(started, workflow.Config.(workflows.PeakThroughputWorkflowConfig))
	}
	return started, current
}

// peakFinderFormOf returns the open form, which must be the peak finder form.
func peakFinderFormOf(t *testing.T, current Form) form[workflows.PeakThroughputWorkflowConfig] {
	t.Helper()
	open, ok := current.(form[workflows.PeakThroughputWorkflowConfig])
	if !ok {
		t.Fatalf("form = %T, want the peak finder form", current)
	}
	return open
}

func TestPeakFinderFormStartsDefaults(t *testing.T) {
	// cloud, database service, tool, scale, min clients, max clients, max trials,
	// warm-up, duration, build timeout, size, confirm
	started, _ := startPeakFinderWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || !reflect.DeepEqual(started[0], workflows.DefaultPeakThroughputConfig()) {
		t.Fatalf("started %+v, want %+v", started, workflows.DefaultPeakThroughputConfig())
	}
}

func TestPeakFinderFormHammerDBAsksWarehouses(t *testing.T) {
	_, current := startPeakFinderWithKeys(t, "enter", "enter", "down", "enter")
	if f := peakFinderFormOf(t, current); f.step != "warehouses" || f.cfg.BenchmarkTool != "hammerdb" {
		t.Fatalf("step %q tool %q, want warehouses and hammerdb", f.step, f.cfg.BenchmarkTool)
	}
	current, _ = press(current, "enter")
	if f := peakFinderFormOf(t, current); f.step != "min clients" {
		t.Fatalf("step = %q, want min clients after warehouses", f.step)
	}
}

func TestPeakFinderFormRejectsInvalidLimits(t *testing.T) {
	_, current := startPeakFinderWithKeys(t, "enter", "enter", "enter", "enter", "6", "0", "0", "enter")
	if f := peakFinderFormOf(t, current); f.step != "min clients" || f.err == nil || f.cfg.PeakFinder.MinClients != 1 {
		t.Fatalf("step %q err %v min clients %d, want min clients with an error and 1 kept", f.step, f.err, f.cfg.PeakFinder.MinClients)
	}
}

func TestPeakFinderFormCustomizesLimits(t *testing.T) {
	started, _ := startPeakFinderWithKeys(t,
		"enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", // through build timeout
		"down", "enter", // customize
		"enter", "enter", "enter", // vCPU, memory, disk
		"8", "enter", // resolution
		"0", ".", "0", "5", "enter", // tolerance
		"enter", // threshold
		"enter", // confirm
	)
	want := workflows.DefaultPeakThroughputConfig()
	want.PeakFinder.Resolution, want.PeakFinder.Tolerance = 8, 0.05
	if len(started) != 1 || !reflect.DeepEqual(started[0], want) {
		t.Fatalf("started %+v, want %+v", started, want)
	}
}

func TestPeakFinderFormConfirmShowsChoices(t *testing.T) {
	_, current := startPeakFinderWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter",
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
