package form

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/elenaochkina/dbtest/internal/console/theme"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
)

// Form is an open form. Next returns the workflow to start after the last
// step, and Back returns nil when it closes the form.
type Form interface {
	Title() string
	Lines() []string
	Move(offset int) Form
	TypeText(text string) Form
	TakesLetters() bool
	Erase() Form
	Next() (Form, *service.Workflow)
	Back() Form
}

// inputKind is what a step takes: a choice from a list, or typed text.
type inputKind int

const (
	choice inputKind = iota
	integer
	decimal
	duration
	integerList
)

// step is one question of a form over the workflow config C.
type step[C any] struct {
	name string
	kind inputKind
	// label names the value in the summary; an empty label leaves it out.
	label string
	// when reports whether the step applies; nil means always.
	when func(form[C]) bool
	// custom steps are asked only after "customize" on the size step, and are
	// in the summary either way.
	custom bool
	// options lists a choice step's choices.
	options func(form[C]) []string
	// get returns the current value as text, set parses text and stores it.
	get func(form[C]) string
	set func(*form[C], string) error
	// show returns the value for the summary; nil uses get.
	show func(form[C]) string
	hint string
	// more returns the steps that follow this one and depend on its value,
	// such as a workload's variables.
	more func(form[C]) []step[C]
}

// form asks for the steps of one workflow and holds the config they fill.
// back on the first step returns parent.
type form[C any] struct {
	name       string
	all        []step[C]
	start      func(C) service.Workflow
	parent     Form
	cfg        C
	customSize bool
	step       string
	cursor     int
	input      string
	err        error
}

// openForm returns the form for the workflow name on its first step, filled
// with cfg.
func openForm[C any](name string, cfg C, steps []step[C], start func(C) service.Workflow, parent Form) form[C] {
	f := form[C]{name: name, all: steps, start: start, parent: parent, cfg: cfg}
	return f.show(f.steps()[0].name)
}

// expanded returns every step, each followed by the steps its more returns.
func (f form[C]) expanded() []step[C] {
	var expanded []step[C]
	for _, s := range f.all {
		expanded = append(expanded, s)
		if s.more != nil {
			expanded = append(expanded, s.more(f)...)
		}
	}
	return expanded
}

// steps returns the steps that apply to the choices made so far, then confirm.
func (f form[C]) steps() []step[C] {
	var shown []step[C]
	for _, s := range f.expanded() {
		if (s.when == nil || s.when(f)) && (!s.custom || f.customSize) {
			shown = append(shown, s)
		}
	}
	return append(shown, step[C]{name: "confirm"})
}

// index returns the position of the current step in steps.
func (f form[C]) index() int {
	return slices.IndexFunc(f.steps(), func(s step[C]) bool { return s.name == f.step })
}

// current returns the step the form is on.
func (f form[C]) current() step[C] {
	return f.steps()[max(0, f.index())]
}

// options returns the choices on the current step, or nil on a number step and on confirm.
func (f form[C]) options() []string {
	if s := f.current(); s.options != nil {
		return s.options(f)
	}
	return nil
}

// show moves to the named step with an empty input. On a choice step the
// cursor is on the current choice if it is an option, otherwise on the first.
func (f form[C]) show(name string) form[C] {
	f.step = name
	f.cursor = 0
	if s := f.current(); s.get != nil {
		f.cursor = max(0, slices.Index(f.options(), s.get(f)))
	}
	f.input = ""
	f.err = nil
	return f
}

func (f form[C]) Title() string {
	return "START WORKFLOW › " + strings.ToUpper(f.name) + " › " + f.step
}

// Move moves the cursor by offset within the options.
func (f form[C]) Move(offset int) Form {
	if options := f.options(); options != nil {
		f.cursor = min(max(0, f.cursor+offset), len(options)-1)
	}
	return f
}

// TypeText adds a character that the current step's kind allows to the input.
func (f form[C]) TypeText(text string) Form {
	allowed := map[inputKind]string{
		integer:     "0123456789",
		decimal:     "0123456789.",
		duration:    "0123456789.hms",
		integerList: "0123456789,",
	}[f.current().kind]
	if allowed != "" && len(text) == 1 && strings.Contains(allowed, text) {
		f.input += text
	}
	return f
}

// TakesLetters reports whether the current step's input takes letters.
func (f form[C]) TakesLetters() bool {
	return f.current().kind == duration
}

// Erase removes the last character of the input.
func (f form[C]) Erase() Form {
	if f.input != "" {
		f.input = f.input[:len(f.input)-1]
	}
	return f
}

// Next stores the current choice, or the current value if nothing was typed,
// and moves to the next step. After the last step it returns the workflow to
// start. Invalid input keeps the step and shows an error.
func (f form[C]) Next() (Form, *service.Workflow) {
	s := f.current()
	text := f.input
	if options := f.options(); options != nil {
		text = options[f.cursor]
	} else if text == "" && s.get != nil {
		text = s.get(f)
	}
	if s.set != nil {
		if err := s.set(&f, text); err != nil {
			f.err = err
			return f, nil
		}
	}
	steps, index := f.steps(), f.index()
	if index == len(steps)-1 {
		workflow := f.start(f.cfg)
		return f, &workflow
	}
	return f.show(steps[index+1].name), nil
}

// Back shows the previous step, or returns the parent on the first step.
func (f form[C]) Back() Form {
	if index := f.index(); index > 0 {
		return f.show(f.steps()[index-1].name)
	}
	return f.parent
}

// Lines draws the step's options with the cursor, the input with its error, or
// the summary, and the keys.
func (f form[C]) Lines() []string {
	var lines []string
	for index, option := range f.options() {
		lines = append(lines, optionLine(option, index == f.cursor))
	}
	s := f.current()
	if s.kind != choice {
		lines = append(lines, theme.Cursor.Render("> "+f.input+"_")+theme.Help.Render("  default "+s.get(f)))
		if f.err != nil {
			lines = append(lines, theme.Level(slog.LevelError).Render(f.err.Error()))
		}
	}
	if s.hint != "" {
		lines = append(lines, theme.Help.Render(s.hint))
	}
	if f.step == "confirm" {
		return append(append(lines, f.summary()...), theme.KeyHelp("start", "enter", "back", "esc", "menu", "m", "exit", "q"))
	}
	if f.TakesLetters() {
		return append(lines, theme.KeyHelp("next", "enter", "back", "esc", "exit", "q"))
	}
	return append(lines, theme.KeyHelp("next", "enter", "back", "esc", "menu", "m", "exit", "q"))
}

// summary returns one line per labelled step that applies, and a cost warning
// outside the local cloud.
func (f form[C]) summary() []string {
	var lines []string
	for _, s := range f.expanded() {
		if s.label == "" || s.when != nil && !s.when(f) {
			continue
		}
		show := s.show
		if show == nil {
			show = s.get
		}
		lines = append(lines, theme.PadRight(s.label, 19)+show(f))
	}
	if cloud := f.start(f.cfg).Cloud; cloud != provider.Local {
		lines = append(lines, theme.Level(slog.LevelWarn).Render("creates "+string(cloud)+" resources that cost money"))
	}
	return lines
}

// optionLine draws one option, marked when the cursor is on it.
func optionLine(option string, selected bool) string {
	if selected {
		return theme.Cursor.Render("> " + option)
	}
	return "  " + option
}
