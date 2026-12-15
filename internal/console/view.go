package console

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/elenaochkina/dbtest/internal/console/theme"
)

func (m model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.WindowTitle = "dbtest"
	return view
}

// render draws the STATUS, ACTIONS (or the open form) and LOG panels to fill the window.
func (m model) render() string {
	if m.width == 0 {
		return ""
	}
	inner := m.width - 4
	status := m.statusLines()
	middleTitle, middle := "ACTIONS", m.actionLines(inner)
	if m.form != nil {
		middleTitle, middle = m.form.Title(), m.form.Lines()
	}
	logHeight := m.height - 4 - len(status) - len(middle)
	if inner < 20 || logHeight < 1 {
		return "terminal too small"
	}

	lines := []string{theme.Rule("┌", "┐", "STATUS", "dbtest", m.width)}
	for _, line := range status {
		lines = append(lines, theme.Row(line, inner))
	}
	lines = append(lines, theme.Rule("├", "┤", middleTitle, "", m.width))
	for _, line := range middle {
		lines = append(lines, theme.Row(line, inner))
	}
	lines = append(lines, theme.Rule("├", "┤", "LOG", "", m.width))
	logLines := m.logLines(logHeight)
	for index := range logHeight {
		line := ""
		if index < len(logLines) {
			line = logLines[index]
		}
		lines = append(lines, theme.Row(line, inner))
	}
	lines = append(lines, theme.Border.Render("└"+strings.Repeat("─", m.width-2)+"┘"))
	return strings.Join(lines, "\n")
}
