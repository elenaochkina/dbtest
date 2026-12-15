package form

import (
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startHammerDBWithKeys opens the hammerdb form from the workflow list,
// presses keys, and returns the configs started and the resulting form.
func startHammerDBWithKeys(t *testing.T, keys ...string) ([]workflows.HammerDBWorkflowConfig, Form) {
	t.Helper()
	current, _ := press(Choose(), "down", "down", "down", "enter")
	current, returned := press(current, keys...)
	var started []workflows.HammerDBWorkflowConfig
	for _, workflow := range returned {
		started = append(started, workflow.Config.(workflows.HammerDBWorkflowConfig))
	}
	return started, current
}

func TestHammerDBFormStartsDefaults(t *testing.T) {
	// cloud, database service, warehouses, virtual users, repetitions, warm-up,
	// duration, build timeout, size, confirm
	started, _ := startHammerDBWithKeys(t, "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || started[0] != defaultHammerDB() {
		t.Fatalf("started %+v, want %+v", started, defaultHammerDB())
	}
}

func TestHammerDBFormStartsChosenLoad(t *testing.T) {
	started, _ := startHammerDBWithKeys(t, "enter", "enter",
		"6", "4", "enter", // warehouses
		"3", "2", "enter", // virtual users
		"enter", "enter", "enter", "enter", "enter", "enter")
	want := defaultHammerDB()
	want.Warehouses, want.VirtualUsers = 64, 32
	if len(started) != 1 || started[0] != want {
		t.Fatalf("started %+v, want %+v", started, want)
	}
}

func TestHammerDBFormConfirmShowsChoices(t *testing.T) {
	_, current := startHammerDBWithKeys(t, "enter", "enter", "enter", "enter", "enter",
		"enter", "enter", "enter", "enter")
	summary := strings.Join(current.Lines(), "\n")
	for _, want := range []string{"warehouses         32", "virtual users      16", "repetitions        3",
		"warm-up            2m", "duration           5m", "build timeout      1h"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary has no %q:\n%s", want, summary)
		}
	}
}
