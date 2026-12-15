package console

import (
	"log/slog"

	tea "charm.land/bubbletea/v2"

	"github.com/elenaochkina/dbtest/internal/console/form"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
)

// handleKey moves the cursor, runs the selected action, retries failed
// services and checks the clouds again, or quits.
func (m model) handleKey(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.form != nil {
		return m.handleFormKey(message)
	}
	switch key := message.String(); key {
	case "left":
		m.cursor = max(0, m.cursor-1)
	case "right":
		m.cursor = min(len(actions)-1, m.cursor+1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if number := int(key[0] - '1'); number < len(actions) {
			m.cursor = number
		}
	case "enter":
		switch action(m.cursor) {
		case actionStartWorkflow:
			m.form = form.Choose()
		case actionExit:
			return m, tea.Quit
		}
	case "r":
		m.retry()
		for index := range m.clouds {
			m.clouds[index].status = provider.Status{}
		}
		return m, checkClouds(m.clouds, m.checkCloud)
	case "q", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// handleFormKey moves the form's cursor or edits its input, shows the next or
// previous step, returns to the menu, and starts the workflow after the last step.
func (m model) handleFormKey(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch message.String() {
	case "up":
		m.form = m.form.Move(-1)
	case "down":
		m.form = m.form.Move(1)
	case "enter":
		next, workflow := m.form.Next()
		if workflow != nil {
			m.form = nil
			return m, startWorkflow(m.startWorkflow, *workflow)
		}
		m.form = next
	case "esc":
		m.form = m.form.Back()
	case "m":
		if m.form.TakesLetters() {
			m.form = m.form.TypeText("m")
		} else {
			m.form = nil
		}
	case "backspace":
		m.form = m.form.Erase()
	case "q", "ctrl+c":
		return m, tea.Quit
	default:
		m.form = m.form.TypeText(message.Text)
	}
	return m, nil
}

// startWorkflow starts workflow and logs an error if it cannot start.
func startWorkflow(start func(service.Workflow) (string, error), workflow service.Workflow) tea.Cmd {
	return func() tea.Msg {
		if _, err := start(workflow); err != nil {
			slog.Error("start "+workflow.Name+" failed", "error", err)
		}
		return nil
	}
}
