package form

import (
	"slices"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// startRecoveryWithKeys opens the recovery form from the workflow list,
// presses keys, and returns the configs started and the resulting form.
func startRecoveryWithKeys(t *testing.T, keys ...string) ([]workflows.RecoveryWorkflowConfig, Form) {
	t.Helper()
	current, _ := Choose().Next()
	current, returned := press(current, keys...)
	var started []workflows.RecoveryWorkflowConfig
	for _, workflow := range returned {
		started = append(started, workflow.Config.(workflows.RecoveryWorkflowConfig))
	}
	return started, current
}

func TestRecoveryFormDockerSkipsHighAvailability(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "enter", "enter")
	if recoveryFormOf(t, current).step != "disruption" {
		t.Fatalf("step = %q, want disruption", recoveryFormOf(t, current).step)
	}
	started, _ := startRecoveryWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || started[0] != workflows.DefaultRecoveryConfig() {
		t.Fatalf("started %+v, want one docker crash recovery", started)
	}
}

func TestRecoveryFormServicesFollowCloud(t *testing.T) {
	for _, test := range []struct {
		keys    []string
		options []string
	}{
		{[]string{"enter"}, []string{"docker"}},
		{[]string{"up", "enter"}, []string{"alloydb", "cloudsql"}},
		{[]string{"up", "up", "enter"}, []string{"aurora", "neon", "rds"}},
	} {
		_, current := startRecoveryWithKeys(t, test.keys...)
		if options := recoveryFormOf(t, current).options(); recoveryFormOf(t, current).step != "database service" || !slices.Equal(options, test.options) {
			t.Errorf("%v: step %q options %v, want database service %v", test.keys, recoveryFormOf(t, current).step, options, test.options)
		}
	}
}

func TestRecoveryFormDisruptionsAndDefaults(t *testing.T) {
	for _, test := range []struct {
		keys    []string
		options []string
		want    string
	}{
		{[]string{"up", "up", "enter", "down", "down", "enter", "enter"}, []string{"restart"}, "restart"},
		{[]string{"up", "up", "enter", "down", "down", "enter", "down", "enter"}, []string{"restart", "failover"}, "restart"},
		{[]string{"up", "up", "enter", "enter", "enter"}, []string{"restart", "crash"}, "crash"},
		{[]string{"up", "up", "enter", "enter", "down", "enter"}, []string{"restart", "crash", "failover"}, "crash"},
	} {
		_, current := startRecoveryWithKeys(t, test.keys...)
		options := recoveryFormOf(t, current).options()
		if !slices.Equal(options, test.options) || options[recoveryFormOf(t, current).cursor] != test.want {
			t.Errorf("%v: options %v at %d, want %v at %s", test.keys, options, recoveryFormOf(t, current).cursor, test.options, test.want)
		}
	}
}

func TestRecoveryFormStartsAuroraFailover(t *testing.T) {
	started, current := startRecoveryWithKeys(t, "up", "up", "enter", "enter", "down", "enter", "down", "enter", "enter", "enter", "enter")
	if len(started) != 1 {
		t.Fatalf("started %d recoveries, want 1", len(started))
	}
	cfg := started[0]
	if cfg.Cloud != provider.AWS || cfg.Provider != provider.Aurora || !cfg.Request.HighAvailability || cfg.Disruption != provider.Failover {
		t.Fatalf("started %+v, want aurora HA failover", cfg)
	}
	if current != nil {
		t.Fatalf("form still open on %q", current.Title())
	}
}

func TestRecoveryFormEscapeGoesBackThenCloses(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "up", "enter", "down", "down", "enter", "enter", "esc")
	if recoveryFormOf(t, current).step != "high availability" {
		t.Fatalf("step = %q, want high availability", recoveryFormOf(t, current).step)
	}
	current, _ = press(current, "esc", "esc", "esc")
	if _, onList := current.(menu); !onList {
		t.Fatalf("form = %v, want the start menu", current)
	}
	current, _ = press(current, "esc")
	if current != nil {
		t.Fatalf("form still open on %q", current.Title())
	}
}

func TestRecoveryFormBackShowsCurrentChoice(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "up", "enter", "down", "down", "enter", "esc")
	if options := recoveryFormOf(t, current).options(); recoveryFormOf(t, current).step != "database service" || options[recoveryFormOf(t, current).cursor] != "rds" {
		t.Fatalf("step %q cursor on %q, want database service on rds", recoveryFormOf(t, current).step, options[recoveryFormOf(t, current).cursor])
	}
	current, _ = press(current, "esc")
	if options := recoveryFormOf(t, current).options(); recoveryFormOf(t, current).step != "cloud" || options[recoveryFormOf(t, current).cursor] != "aws" {
		t.Fatalf("step %q cursor on %q, want cloud on aws", recoveryFormOf(t, current).step, options[recoveryFormOf(t, current).cursor])
	}
}

func TestRecoveryFormStartsCustomSize(t *testing.T) {
	started, _ := startRecoveryWithKeys(t,
		"enter", "enter", "enter", // local, docker, crash
		"5", "enter", // repetitions
		"down", "enter", // customize
		"0", ".", "5", "enter", // vCPU
		"1", ".", "5", "enter", // memory GiB
		"2", "0", "enter", // disk GiB
		"enter", // scale
		"enter", // confirm
	)
	want := workflows.DefaultRecoveryConfig()
	want.Repetitions = 5
	want.Request.VCPU = 0.5
	want.Request.MemoryMiB = 1536
	want.Request.DiskGiB = 20
	if len(started) != 1 || started[0] != want {
		t.Fatalf("started %+v, want %+v", started, want)
	}
}

func TestDatabaseServiceSetsItsDefaultSize(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "enter", "down", "enter") // gcp, cloudsql
	request := recoveryFormOf(t, current).cfg.Request
	if want := defaultRequest(provider.CloudSQL); request != want || request.MemoryMiB != 53248 {
		t.Fatalf("request = %+v, want %+v", request, want)
	}
}

func TestDatabaseServiceKeepsCustomizedSize(t *testing.T) {
	_, current := startRecoveryWithKeys(t,
		"enter", "enter", "enter", "enter", // local, docker, crash, repetitions
		"down", "enter", // customize
		"4", "enter", // vCPU
	)
	current, _ = press(current, "esc", "esc", "esc", "esc", "esc", "enter")
	form := recoveryFormOf(t, current)
	if form.step != "disruption" || form.cfg.Request.VCPU != 4 {
		t.Fatalf("step = %q, vCPU = %v, want disruption and 4", form.step, form.cfg.Request.VCPU)
	}
}

func TestRecoveryFormRejectsInvalidNumber(t *testing.T) {
	started, current := startRecoveryWithKeys(t, "enter", "enter", "enter", "0", "enter")
	if recoveryFormOf(t, current).step != "repetitions" || recoveryFormOf(t, current).err == nil {
		t.Fatalf("step = %q, err = %v, want repetitions with an error", recoveryFormOf(t, current).step, recoveryFormOf(t, current).err)
	}
	current, _ = press(current, "backspace", "x", "2", "enter")
	if recoveryFormOf(t, current).step != "size" || recoveryFormOf(t, current).cfg.Repetitions != 2 {
		t.Fatalf("step = %q, repetitions = %d, want size and 2", recoveryFormOf(t, current).step, recoveryFormOf(t, current).cfg.Repetitions)
	}
	if len(started) != 0 {
		t.Fatal("started a recovery")
	}
}

func TestRecoveryFormConfirmShowsChoices(t *testing.T) {
	for _, test := range []struct {
		keys        []string
		want        []string
		wantWarning bool
	}{
		{[]string{"enter", "enter", "enter", "enter", "enter"}, []string{"cloud              local", "database service   docker", "crash", "vCPU               8", "memory             64 GiB", "disk               200 GiB"}, false},
		{[]string{"up", "up", "enter", "enter", "down", "enter", "down", "enter", "enter", "enter"}, []string{"cloud              aws", "database service   aurora", "high availability  yes", "failover"}, true},
	} {
		started, current := startRecoveryWithKeys(t, test.keys...)
		if recoveryFormOf(t, current).step != "confirm" || len(started) != 0 {
			t.Fatalf("%v: step = %q, started %d, want confirm and none started", test.keys, recoveryFormOf(t, current).step, len(started))
		}
		summary := strings.Join(current.Lines(), "\n")
		for _, want := range test.want {
			if !strings.Contains(summary, want) {
				t.Errorf("%v: summary has no %q:\n%s", test.keys, want, summary)
			}
		}
		if hasWarning := strings.Contains(summary, "resources that cost money"); hasWarning != test.wantWarning {
			t.Errorf("%v: cost warning shown = %v, want %v", test.keys, hasWarning, test.wantWarning)
		}
	}
}

func TestRecoveryFormEscapeFromConfirmGoesBack(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "enter", "enter", "enter", "enter", "enter", "esc")
	if recoveryFormOf(t, current).step != "size" {
		t.Fatalf("step = %q, want size", recoveryFormOf(t, current).step)
	}
}

// recoveryFormOf returns the open form, which must be the recovery form.
func recoveryFormOf(t *testing.T, current Form) form[workflows.RecoveryWorkflowConfig] {
	t.Helper()
	open, ok := current.(form[workflows.RecoveryWorkflowConfig])
	if !ok {
		t.Fatalf("form = %T, want the recovery form", current)
	}
	return open
}
