package console

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/elenaochkina/dbtest/internal/console/form"
	"github.com/elenaochkina/dbtest/internal/logbus"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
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
			{name: "grafana", state: service.StateStarting},
			{name: "prometheus", state: service.StateStarting},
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
	if current.form == nil || current.form.Title() != "START WORKFLOW" {
		t.Fatalf("form = %v, want the workflow list", current.form)
	}
	if lines := current.form.Lines(); !strings.Contains(lines[0], "recovery") {
		t.Fatalf("workflow list = %q, want recovery first", lines)
	}
}

func TestWorkflowListEscapeCloses(t *testing.T) {
	current := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("esc"))
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.Title())
	}
}

func TestMenuKeyClosesForm(t *testing.T) {
	current := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("enter"), keyPress("m"))
	if current.form != nil {
		t.Fatalf("form still open on %q", current.form.Title())
	}
}

// letterForm is an open form whose step takes letters; it keeps what was typed.
type letterForm struct {
	form.Form
	typed string
}

func (l letterForm) TakesLetters() bool { return true }

func (l letterForm) TypeText(text string) form.Form {
	l.typed += text
	return l
}

func TestMenuKeyTypesWhenStepTakesLetters(t *testing.T) {
	current := newTestModel()
	current.form = letterForm{}
	current = send(current, keyPress("m"))
	if typed, ok := current.form.(letterForm); !ok || typed.typed != "m" {
		t.Fatalf("form = %#v, want m typed", current.form)
	}
}

func TestFormStartsWorkflowTwice(t *testing.T) {
	// Six steps start the first; the menu, the workflow list and six steps start the second.
	var started []service.Workflow
	current := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("enter"))
	current.startWorkflow = func(workflow service.Workflow) (string, error) {
		started = append(started, workflow)
		return "recovery-test", nil
	}
	for range 14 {
		next, command := current.Update(keyPress("enter"))
		current = next.(model)
		if command != nil {
			command()
		}
	}
	if len(started) != 2 {
		t.Fatalf("started %d recoveries, want 2", len(started))
	}
}

func TestQuitKeyQuitsForm(t *testing.T) {
	_, command := send(newTestModel(), keyPress("1"), keyPress("enter"), keyPress("enter")).Update(keyPress("q"))
	if command == nil {
		t.Fatal("q in the form returned no command")
	}
	if _, isQuit := command().(tea.QuitMsg); !isQuit {
		t.Fatal("q in the form did not quit")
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
	if len(lines) != 9 {
		t.Fatalf("got %d status lines, want 9", len(lines))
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
		if line := current.statusLines()[6+index]; !strings.HasPrefix(line, name) || !strings.Contains(line, "checking") {
			t.Fatalf("line %d = %q, want %s checking", 6+index, line, name)
		}
	}
	current = send(current, cloudStatusMsg{name: provider.AWS, status: provider.Status{State: provider.StateNeedsLogin, Detail: "token expired"}})
	if line := current.statusLines()[6]; !strings.Contains(line, "needs login") || !strings.HasSuffix(line, " token expired") {
		t.Fatalf("aws line = %q, want needs login and the detail", line)
	}
	if line := current.statusLines()[7]; !strings.Contains(line, "checking") {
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
