package form

import (
	"github.com/elenaochkina/dbtest/internal/console/theme"
	"github.com/elenaochkina/dbtest/internal/service"
)

// startableWorkflows lists the workflows "start workflow" offers, each with
// the function that opens its form.
var startableWorkflows = []struct {
	name string
	open func(parent Form) Form
}{
	{"recovery", openRecoveryForm},
	{"pgbench", openPgbenchForm},
	{"peakfinder", openPeakFinderForm},
	{"hammerdb", openHammerDBForm},
}

// Choose returns the workflow list, the first step of "start workflow".
func Choose() Form {
	return workflowChoice{}
}

// workflowChoice is the first step of "start workflow": the list of workflows.
type workflowChoice struct {
	cursor int
}

func (w workflowChoice) Title() string {
	return "START WORKFLOW"
}

func (w workflowChoice) Lines() []string {
	var lines []string
	for index, workflow := range startableWorkflows {
		lines = append(lines, optionLine(workflow.name, index == w.cursor))
	}
	return append(lines, theme.KeyHelp("next", "enter", "back", "esc", "menu", "m", "exit", "q"))
}

func (w workflowChoice) Move(offset int) Form {
	w.cursor = min(max(0, w.cursor+offset), len(startableWorkflows)-1)
	return w
}

func (w workflowChoice) TypeText(string) Form {
	return w
}

func (w workflowChoice) TakesLetters() bool {
	return false
}

func (w workflowChoice) Erase() Form {
	return w
}

// Next opens the chosen workflow's form, which returns here on Back.
func (w workflowChoice) Next() (Form, *service.Workflow) {
	return startableWorkflows[w.cursor].open(w), nil
}

// Back closes the form.
func (w workflowChoice) Back() Form {
	return nil
}
