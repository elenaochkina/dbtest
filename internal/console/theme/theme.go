// Package theme holds the console's styles and the helpers that draw with them.
package theme

import (
	"log/slog"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/elenaochkina/dbtest/internal/service"
)

var (
	Border      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	Cursor      = lipgloss.NewStyle().Bold(true)
	Time        = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	Help        = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	keyStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	actionStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("183"))

	States = map[service.State]lipgloss.Style{
		service.StateStarting: lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		service.StateUp:       lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		service.StateError:    lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
	}
)

// Level returns yellow for warnings, red for errors and plain otherwise.
func Level(level slog.Level) lipgloss.Style {
	switch {
	case level >= slog.LevelError:
		return States[service.StateError]
	case level >= slog.LevelWarn:
		return States[service.StateStarting]
	}
	return lipgloss.NewStyle()
}

// Rule draws a horizontal border line with a title on the left and an
// optional label on the right.
func Rule(left, right, title, label string, width int) string {
	head := "─ " + titleStyle.Render(title) + " "
	tail := ""
	if label != "" {
		tail = " " + titleStyle.Render(label) + " ─"
	}
	fill := max(0, width-2-lipgloss.Width(head)-lipgloss.Width(tail))
	return Border.Render(left) + head + Border.Render(strings.Repeat("─", fill)) + tail + Border.Render(right)
}

// Row draws one content line between side borders, cut or padded to width.
func Row(content string, width int) string {
	content = lipgloss.NewStyle().MaxWidth(width).Render(content)
	side := Border.Render("│")
	return side + " " + PadRight(content, width) + " " + side
}

// PadRight adds spaces until the text is width cells wide.
func PadRight(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// KeyHelp shows action and key pairs, each action in lilac and its key in
// white, separated by grey dots.
func KeyHelp(actionsAndKeys ...string) string {
	var pairs []string
	for index := 0; index+1 < len(actionsAndKeys); index += 2 {
		pairs = append(pairs, actionStyle.Render(actionsAndKeys[index])+" "+keyStyle.Render(actionsAndKeys[index+1]))
	}
	return strings.Join(pairs, Help.Render(" · "))
}
