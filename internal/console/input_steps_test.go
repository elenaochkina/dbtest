package console

import (
	"slices"
	"testing"
	"time"

	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
)

type inputConfig struct {
	Duration time.Duration
	Clients  []int
}

// openInputForm returns a form with a duration step of at least a minute,
// starting at 10m, then a client list step starting at 8,32.
func openInputForm() form[inputConfig] {
	steps := []step[inputConfig]{
		durationStep("duration", "duration", time.Minute, func(cfg *inputConfig) *time.Duration { return &cfg.Duration }),
		clientListStep("clients", "clients", func(cfg *inputConfig) *[]int { return &cfg.Clients }),
	}
	return openForm("input", inputConfig{Duration: 10 * time.Minute, Clients: []int{8, 32}}, steps,
		func(inputConfig) service.Workflow { return service.Workflow{Cloud: provider.Local} }, nil)
}

func TestDurationStepParses(t *testing.T) {
	for text, want := range map[string]time.Duration{"90s": 90 * time.Second, "10m": 10 * time.Minute, "1h30m": 90 * time.Minute, "1.5h": 90 * time.Minute} {
		f := openInputForm()
		if err := f.current().set(&f, text); err != nil || f.cfg.Duration != want {
			t.Errorf("%q: duration = %v, err = %v, want %v", text, f.cfg.Duration, err, want)
		}
	}
}

func TestDurationStepRejects(t *testing.T) {
	for _, text := range []string{"", "10", "m", "59s"} {
		f := openInputForm()
		if err := f.current().set(&f, text); err == nil || f.cfg.Duration != 10*time.Minute {
			t.Errorf("%q: duration = %v, err = %v, want an error and 10m kept", text, f.cfg.Duration, err)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0s", 30 * time.Second: "30s", 90 * time.Second: "1m30s",
		10 * time.Minute: "10m", time.Hour: "1h", 90 * time.Minute: "1h30m"} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestClientListStepParses(t *testing.T) {
	f := openInputForm().show("clients")
	if get := f.current().get(f); get != "8,32" {
		t.Fatalf("get = %q, want 8,32", get)
	}
	if err := f.current().set(&f, "8,32,128"); err != nil || !slices.Equal(f.cfg.Clients, []int{8, 32, 128}) {
		t.Fatalf("clients = %v, err = %v, want [8 32 128]", f.cfg.Clients, err)
	}
}

func TestClientListStepRejects(t *testing.T) {
	for _, text := range []string{"", ",", "8,", "8,,32", "0,8"} {
		f := openInputForm().show("clients")
		if err := f.current().set(&f, text); err == nil || !slices.Equal(f.cfg.Clients, []int{8, 32}) {
			t.Errorf("%q: clients = %v, err = %v, want an error and 8,32 kept", text, f.cfg.Clients, err)
		}
	}
}

// On the duration step "m" types; on the client list step it opens the menu.
func TestTypedKeysFollowStepKind(t *testing.T) {
	current := newTestModel()
	current.form = openInputForm()
	current = send(current, keyPress("5"), keyPress("s"), keyPress("enter"))
	if f := current.form.(form[inputConfig]); f.step != "duration" || f.err == nil {
		t.Fatalf("step = %q, err = %v, want duration with an error", f.step, f.err)
	}
	current = send(current, keyPress("backspace"), keyPress("backspace"),
		keyPress("1"), keyPress("x"), keyPress("h"), keyPress("3"), keyPress("0"), keyPress("m"), keyPress("enter"))
	if f := current.form.(form[inputConfig]); f.step != "clients" || f.cfg.Duration != 90*time.Minute {
		t.Fatalf("step = %q, duration = %v, want clients and 1h30m", f.step, f.cfg.Duration)
	}
	if current = send(current, keyPress("m")); current.form != nil {
		t.Fatal("m on the client list step did not open the menu")
	}
}
