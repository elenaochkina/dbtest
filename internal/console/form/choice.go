package form

import (
	"github.com/elenaochkina/dbtest/internal/console/theme"
	"github.com/elenaochkina/dbtest/internal/service"
)

// menuEntry is one line of a menu and the function that opens it.
type menuEntry struct {
	name string
	open func(parent Form) Form
}

// startEntries lists what "start workflow" offers.
var startEntries = []menuEntry{
	{"recovery", openRecoveryForm},
	{"benchmark", openBenchmarkMenu},
}

// benchmarkEntries lists the kinds of benchmark.
var benchmarkEntries = []menuEntry{
	{"single benchmark", openSingleBenchmarkForm},
	{"max throughput benchmark", openPeakFinderForm},
}

// Choose returns the first menu of "start workflow".
func Choose() Form {
	return menu{title: "START WORKFLOW", entries: startEntries}
}

// openBenchmarkMenu returns the menu of benchmark kinds, which returns to parent on Back.
func openBenchmarkMenu(parent Form) Form {
	return menu{title: "START WORKFLOW › BENCHMARK", entries: benchmarkEntries, parent: parent}
}

// menu is a list of entries to open. The first menu has no parent.
type menu struct {
	title   string
	entries []menuEntry
	cursor  int
	parent  Form
}

func (m menu) Title() string {
	return m.title
}

func (m menu) Lines() []string {
	var lines []string
	for index, entry := range m.entries {
		lines = append(lines, optionLine(entry.name, index == m.cursor))
	}
	return append(lines, theme.KeyHelp("next", "enter", "back", "esc", "menu", "m", "exit", "q"))
}

func (m menu) Move(offset int) Form {
	m.cursor = min(max(0, m.cursor+offset), len(m.entries)-1)
	return m
}

func (m menu) TypeText(string) Form {
	return m
}

func (m menu) TakesLetters() bool {
	return false
}

func (m menu) Erase() Form {
	return m
}

// Next opens the chosen entry, which returns here on Back.
func (m menu) Next() (Form, *service.Workflow) {
	return m.entries[m.cursor].open(m), nil
}

// Back returns the parent menu, or closes the first menu.
func (m menu) Back() Form {
	return m.parent
}
