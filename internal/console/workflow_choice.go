package console

import "github.com/elenaochkina/dbtest/internal/service"

// startableWorkflows lists the workflows "start workflow" offers, each with
// the function that opens its form.
var startableWorkflows = []struct {
	name string
	open func(parent workflowForm) workflowForm
}{
	{"recovery", openRecoveryForm},
}

// workflowChoice is the first step of "start workflow": the list of workflows.
type workflowChoice struct {
	cursor int
}

func (w workflowChoice) title() string {
	return "START WORKFLOW"
}

func (w workflowChoice) lines() []string {
	var lines []string
	for index, workflow := range startableWorkflows {
		lines = append(lines, optionLine(workflow.name, index == w.cursor))
	}
	return append(lines, keyHelp("next", "enter", "back", "esc", "menu", "m", "exit", "q"))
}

func (w workflowChoice) move(offset int) workflowForm {
	w.cursor = min(max(0, w.cursor+offset), len(startableWorkflows)-1)
	return w
}

func (w workflowChoice) typeText(string) workflowForm {
	return w
}

func (w workflowChoice) takesLetters() bool {
	return false
}

func (w workflowChoice) erase() workflowForm {
	return w
}

// next opens the chosen workflow's form, which returns here on back.
func (w workflowChoice) next() (workflowForm, *service.Workflow) {
	return startableWorkflows[w.cursor].open(w), nil
}

// back closes the form.
func (w workflowChoice) back() workflowForm {
	return nil
}
