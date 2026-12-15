package console

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/elenaochkina/dbtest/internal/logbus"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// newTestModel returns a model with all services starting, no event or log
// feed, a retry that does nothing, and aws and local clouds whose check reports ready.
func newTestModel() model {
	return model{
		services: []serviceStatus{
			{name: "state db", state: service.StateStarting},
			{name: "temporal", state: service.StateStarting},
			{name: "telemetry", state: service.StateStarting},
			{name: "worker", state: service.StateStarting},
		},
		retry:  func() {},
		clouds: []cloudStatus{{name: provider.AWS}, {name: provider.Local}},
		checkCloud: func(context.Context, provider.CloudName) provider.Status {
			return provider.Status{State: provider.StateReady, Detail: "role dbtest"}
		},
	}
}

// send passes each message to Update and returns the resulting model.
func send(current model, messages ...tea.Msg) model {
	for _, message := range messages {
		next, _ := current.Update(message)
		current = next.(model)
	}
	return current
}

func keyPress(key string) tea.KeyPressMsg {
	switch key {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	}
	return tea.KeyPressMsg{Code: rune(key[0]), Text: key}
}

func TestCursorStopsAtTop(t *testing.T) {
	current := send(newTestModel(), keyPress("right"), keyPress("left"), keyPress("left"))
	if current.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", current.cursor)
	}
}

func TestCursorStopsAtBottom(t *testing.T) {
	current := newTestModel()
	for range len(actions) + 3 {
		current = send(current, keyPress("right"))
	}
	if want := len(actions) - 1; current.cursor != want {
		t.Fatalf("cursor = %d, want %d", current.cursor, want)
	}
}

func TestDigitSelectsAction(t *testing.T) {
	current := send(newTestModel(), keyPress("2"))
	if current.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", current.cursor)
	}
}

func TestDigitPastLastActionIsIgnored(t *testing.T) {
	current := send(newTestModel(), keyPress("2"), keyPress(fmt.Sprint(len(actions)+1)))
	if current.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", current.cursor)
	}
}

func TestQuitKeys(t *testing.T) {
	for _, keys := range [][]string{{"q"}, {"2", "enter"}} {
		current := newTestModel()
		var command tea.Cmd
		for _, key := range keys {
			var next tea.Model
			next, command = current.Update(keyPress(key))
			current = next.(model)
		}
		if command == nil {
			t.Fatalf("%v: no command, want quit", keys)
		}
		if _, isQuit := command().(tea.QuitMsg); !isQuit {
			t.Fatalf("%v: command is not quit", keys)
		}
	}
}

func TestStartWorkflowListsWorkflows(t *testing.T) {
	next, command := send(newTestModel(), keyPress("1")).Update(keyPress("enter"))
	current := next.(model)
	if command != nil {
		t.Fatal("enter on start workflow returned a command")
	}
	if current.form == nil || current.form.title() != "START WORKFLOW" {
		t.Fatalf("form = %v, want the workflow list", current.form)
	}
	if lines := current.form.lines(); !strings.Contains(lines[0], "recovery") {
		t.Fatalf("workflow list = %q, want recovery first", lines)
	}
}

func TestWorkflowListEscapeCloses(t *testing.T) {
	current := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("esc"))
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.title())
	}
}

// startRecoveryWithKeys opens the recovery form, presses keys, and returns
// the configs started and the resulting model.
func startRecoveryWithKeys(t *testing.T, keys ...string) ([]workflows.RecoveryWorkflowConfig, model) {
	t.Helper()
	var started []workflows.RecoveryWorkflowConfig
	current := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("enter"))
	current.startWorkflow = func(workflow service.Workflow) (string, error) {
		started = append(started, workflow.Config.(workflows.RecoveryWorkflowConfig))
		return "recovery-test", nil
	}
	for _, key := range keys {
		next, command := current.Update(keyPress(key))
		current = next.(model)
		if command != nil {
			command()
		}
	}
	return started, current
}

func TestRecoveryFormDockerSkipsHighAvailability(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "enter", "enter")
	if recoveryFormOf(t, current).step != "disruption" {
		t.Fatalf("step = %q, want disruption", recoveryFormOf(t, current).step)
	}
	started, _ := startRecoveryWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 1 || started[0] != defaultRecovery() {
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
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.title())
	}
}

func TestRecoveryFormEscapeGoesBackThenCloses(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "up", "enter", "down", "down", "enter", "enter", "esc")
	if recoveryFormOf(t, current).step != "high availability" {
		t.Fatalf("step = %q, want high availability", recoveryFormOf(t, current).step)
	}
	current = send(current, keyPress("esc"), keyPress("esc"), keyPress("esc"))
	if _, onList := current.form.(workflowChoice); !onList {
		t.Fatalf("form = %v, want the workflow list", current.form)
	}
	current = send(current, keyPress("esc"))
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.title())
	}
}

func TestRecoveryFormBackShowsCurrentChoice(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "up", "enter", "down", "down", "enter", "esc")
	if options := recoveryFormOf(t, current).options(); recoveryFormOf(t, current).step != "database service" || options[recoveryFormOf(t, current).cursor] != "rds" {
		t.Fatalf("step %q cursor on %q, want database service on rds", recoveryFormOf(t, current).step, options[recoveryFormOf(t, current).cursor])
	}
	current = send(current, keyPress("esc"))
	if options := recoveryFormOf(t, current).options(); recoveryFormOf(t, current).step != "cloud" || options[recoveryFormOf(t, current).cursor] != "aws" {
		t.Fatalf("step %q cursor on %q, want cloud on aws", recoveryFormOf(t, current).step, options[recoveryFormOf(t, current).cursor])
	}
}

func TestRecoveryFormMenuKeyCloses(t *testing.T) {
	_, current := startRecoveryWithKeys(t, "up", "up", "enter", "down", "enter", "enter", "m")
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.title())
	}
}

func TestRecoveryFormStartsTwice(t *testing.T) {
	// Six steps start the first; the menu, the workflow list and six steps start the second.
	started, _ := startRecoveryWithKeys(t, "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter")
	if len(started) != 2 {
		t.Fatalf("started %d recoveries, want 2", len(started))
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
	want := defaultRecovery()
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
	current = send(current, keyPress("esc"), keyPress("esc"), keyPress("esc"), keyPress("esc"), keyPress("esc"), keyPress("enter"))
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
	current = send(current, keyPress("backspace"), keyPress("x"), keyPress("2"), keyPress("enter"))
	if recoveryFormOf(t, current).step != "size" || recoveryFormOf(t, current).cfg.Repetitions != 2 {
		t.Fatalf("step = %q, repetitions = %d, want size and 2", recoveryFormOf(t, current).step, recoveryFormOf(t, current).cfg.Repetitions)
	}
	if len(started) != 0 {
		t.Fatal("started a recovery")
	}
}

func TestRecoveryFormQuitKeyQuits(t *testing.T) {
	_, command := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("enter")).Update(keyPress("q"))
	if command == nil {
		t.Fatal("q in the form returned no command")
	}
	if _, isQuit := command().(tea.QuitMsg); !isQuit {
		t.Fatal("q in the form did not quit")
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
		summary := strings.Join(current.form.lines(), "\n")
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

func TestServiceStateIsStored(t *testing.T) {
	current := send(newTestModel(), service.Event{Name: "temporal", State: service.StateUp, Detail: "localhost:7233"})
	temporal := current.services[1]
	if temporal.state != service.StateUp || temporal.detail != "localhost:7233" {
		t.Fatalf("temporal = %+v, want up at localhost:7233", temporal)
	}
	if current.services[0].state != service.StateStarting {
		t.Fatal("state db changed too")
	}
}

func TestStatusShowsOneLinePerDetailLine(t *testing.T) {
	current := send(newTestModel(), service.Event{Name: "temporal", State: service.StateUp, Detail: "API\tlocalhost:7233\nUI\thttp://localhost:8233"})
	lines := current.statusLines()
	if len(lines) != 7 {
		t.Fatalf("got %d status lines, want 7", len(lines))
	}
	for index, want := range [][2]string{{"temporal API", "localhost:7233"}, {"temporal UI", "http://localhost:8233"}} {
		if line := lines[1+index]; !strings.HasPrefix(line, want[0]+" ") || !strings.HasSuffix(line, " "+want[1]) {
			t.Fatalf("line %d = %q, want %s ... %s", 1+index, line, want[0], want[1])
		}
	}
}

func TestRetryKeyCallsRetry(t *testing.T) {
	retries := 0
	current := newTestModel()
	current.retry = func() { retries++ }
	send(current, keyPress("r"))
	if retries != 1 {
		t.Fatalf("retry called %d times, want 1", retries)
	}
}

func TestLogKeepsNewestLines(t *testing.T) {
	batch := make(logBatchMsg, logCapacity+5)
	for index := range batch {
		batch[index] = logbus.Line{Time: time.Now(), Message: fmt.Sprint(index)}
	}
	current := send(newTestModel(), batch)
	if len(current.log) != logCapacity {
		t.Fatalf("log has %d lines, want %d", len(current.log), logCapacity)
	}
	if current.log[0].Message != "5" {
		t.Fatalf("oldest line = %q, want 5", current.log[0].Message)
	}
}

func TestRenderFillsWindow(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 15}, {Width: 80, Height: 24}, {Width: 200, Height: 60}} {
		lines := strings.Split(send(newTestModel(), size).render(), "\n")
		if len(lines) != size.Height {
			t.Errorf("%dx%d: %d lines", size.Width, size.Height, len(lines))
		}
		for number, line := range lines {
			if width := lipgloss.Width(line); width != size.Width {
				t.Errorf("%dx%d: line %d is %d wide", size.Width, size.Height, number, width)
			}
		}
	}
}

func TestRenderTooSmall(t *testing.T) {
	current := send(newTestModel(), tea.WindowSizeMsg{Width: 30, Height: 8})
	if got := current.render(); got != "terminal too small" {
		t.Fatalf("render = %q, want terminal too small", got)
	}
}

func TestCloudRowsShowCheckingThenResult(t *testing.T) {
	current := newTestModel()
	for index, name := range []string{"aws ", "local "} {
		if line := current.statusLines()[4+index]; !strings.HasPrefix(line, name) || !strings.Contains(line, "checking") {
			t.Fatalf("line %d = %q, want %s checking", 4+index, line, name)
		}
	}
	current = send(current, cloudStatusMsg{name: provider.AWS, status: provider.Status{State: provider.StateNeedsLogin, Detail: "token expired"}})
	if line := current.statusLines()[4]; !strings.Contains(line, "needs login") || !strings.HasSuffix(line, " token expired") {
		t.Fatalf("aws line = %q, want needs login and the detail", line)
	}
	if line := current.statusLines()[5]; !strings.Contains(line, "checking") {
		t.Fatalf("local line = %q, want still checking", line)
	}
}

func TestRetryKeyChecksCloudsAgain(t *testing.T) {
	checks := 0
	ready := provider.Status{State: provider.StateReady, Detail: "role dbtest"}
	current := send(newTestModel(), cloudStatusMsg{name: provider.AWS, status: ready}, cloudStatusMsg{name: provider.Local, status: ready})
	current.checkCloud = func(context.Context, provider.CloudName) provider.Status {
		checks++
		return provider.Status{State: provider.StateMisconfigured, Detail: "missing AWS_REGION"}
	}
	next, command := current.Update(keyPress("r"))
	current = next.(model)
	if current.clouds[0].status.State != "" || current.clouds[1].status.State != "" || command == nil {
		t.Fatalf("clouds = %+v, command = %v, want checking and a command", current.clouds, command)
	}
	for _, message := range command().(tea.BatchMsg) {
		current = send(current, message())
	}
	if checks != 2 || current.clouds[0].status.State != provider.StateMisconfigured {
		t.Fatalf("checks = %d, clouds = %+v, want 2 checks and misconfigured", checks, current.clouds)
	}
}

// recoveryFormOf returns the model's open form, which must be the recovery form.
func recoveryFormOf(t *testing.T, current model) form[workflows.RecoveryWorkflowConfig] {
	t.Helper()
	open, ok := current.form.(form[workflows.RecoveryWorkflowConfig])
	if !ok {
		t.Fatalf("form = %T, want the recovery form", current.form)
	}
	return open
}
