package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// dialog is shown over the current screen and gets every key until it closes itself (by
// setting m.dialog to nil).
type dialog interface {
	update(m *model, k tea.KeyMsg) tea.Cmd
	view(m *model) string
}

// confirmDialog asks y/N before an action runs.
type confirmDialog struct {
	p    *pending
	text string
}

func (d *confirmDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "y", "Y":
		m.dialog = nil
		return m.run(d.p)
	case "n", "N", "esc", "q":
		m.dialog = nil
		m.setStatus("Cancelled.", false)
	}
	return nil
}

func (d *confirmDialog) view(*model) string {
	return d.text + "\n\n" + sKey.Render("y") + " yes   " + sKey.Render("n") + " no"
}

// inputDialog asks for an action's input.
type inputDialog struct {
	p      *pending
	prompt string
	input  textinput.Model
}

func newInputDialog(p *pending, prompt, initial string) *inputDialog {
	d := &inputDialog{p: p, prompt: prompt, input: textinput.New()}
	d.input.SetValue(initial)
	d.input.CursorEnd()
	return d
}

func (d *inputDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyEsc:
		m.dialog = nil
		m.setStatus("Cancelled.", false)
		return nil
	case tea.KeyEnter:
		m.dialog = nil
		d.p.input = d.input.Value()
		if !d.p.act.secret {
			d.p.input = strings.TrimSpace(d.p.input)
		}
		return m.proceed(d.p)
	}
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(k)
	return cmd
}

func (d *inputDialog) view(*model) string {
	return d.prompt + "\n\n" + d.input.View() + "\n\n" + sDim.Render("enter to continue, esc to cancel")
}

// option is one entry of a choice.
type option struct{ value, hint string }

// choices asks to pick one of the options, or any number of them with many. initial are the options
// chosen at first.
type choices struct {
	prompt  string
	options []option
	many    bool
	initial []string
}

// choiceDialog picks an action's input from a list. Several values are joined with commas.
type choiceDialog struct {
	choices
	p      *pending
	cursor int
	picked []string
}

func newChoiceDialog(p *pending, c choices) *choiceDialog {
	d := &choiceDialog{choices: c, p: p, picked: slices.Clone(c.initial)}
	d.cursor = max(0, slices.IndexFunc(c.options, func(o option) bool { return slices.Contains(c.initial, o.value) }))
	return d
}

func (d *choiceDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "up", "k", "shift+tab":
		d.cursor = (d.cursor - 1 + len(d.options)) % len(d.options)
	case "down", "j", "tab":
		d.cursor = (d.cursor + 1) % len(d.options)
	case " ", "x":
		if d.many {
			d.toggle(d.options[d.cursor].value)
		}
	case "enter":
		if !d.many {
			d.picked = []string{d.options[d.cursor].value}
		}
		if len(d.picked) == 0 {
			return nil // at least one: the dialog says how to choose it
		}
		m.dialog = nil
		d.p.input = strings.Join(d.picked, ",")
		return m.proceed(d.p)
	case "esc", "q":
		m.dialog = nil
		m.setStatus("Cancelled.", false)
	}
	return nil
}

// toggle adds or removes a value, keeping the options' order.
func (d *choiceDialog) toggle(value string) {
	var picked []string
	for _, o := range d.options {
		if slices.Contains(d.picked, o.value) != (o.value == value) {
			picked = append(picked, o.value)
		}
	}
	d.picked = picked
}

func (d *choiceDialog) view(*model) string {
	width := 0
	for _, o := range d.options {
		width = max(width, len(o.value))
	}
	lines := []string{d.prompt, ""}
	for i, o := range d.options {
		cursor, value := "  ", o.value
		if i == d.cursor {
			cursor, value = sKey.Render("› "), sKey.Render(o.value)
		}
		if d.many {
			mark := "[ ] "
			if slices.Contains(d.picked, o.value) {
				mark = "[x] "
			}
			cursor += mark
		}
		line := cursor + value
		if o.hint != "" {
			line += strings.Repeat(" ", width-len(o.value)+2) + sDim.Render(o.hint)
		}
		lines = append(lines, line)
	}
	help := "↑/↓ to choose, enter to continue, esc to cancel"
	if d.many {
		help = "↑/↓ to move, space to select, enter to continue, esc to cancel"
	}
	return strings.Join(append(lines, "", sDim.Render(help)), "\n")
}

// revealDialog shows a secret once (a new token, an invite command), or a guide.
type revealDialog struct {
	title, body string
	guide       bool // nothing secret in it
}

func (d *revealDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	closeOnDismiss(m, k)
	return nil
}

func (d *revealDialog) view(*model) string {
	help := "This is shown only once. enter to close"
	if d.guide {
		help = "enter to close"
	}
	return sTitle.Render(d.title) + "\n\n" + d.body + "\n\n" + sDim.Render(help)
}

// helpDialog lists the keys.
type helpDialog struct{}

func (helpDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	closeOnDismiss(m, k)
	return nil
}

func (helpDialog) view(m *model) string { return helpText(m.current().def.actions) }

func closeOnDismiss(m *model, k tea.KeyMsg) {
	switch k.String() {
	case "enter", "esc", "q", "?":
		m.dialog = nil
	}
}

// waitDialog is shown while a wait step runs; esc cancels it.
type waitDialog struct {
	title, text string
	cancel      context.CancelFunc
}

func (d *waitDialog) update(_ *model, k tea.KeyMsg) tea.Cmd {
	if k.Type == tea.KeyEsc {
		d.cancel()
	}
	return nil
}

func (d *waitDialog) view(m *model) string {
	return sTitle.Render(d.title) + "\n\n" + d.text + "\n\n" + m.spinner.View() + sDim.Render(" waiting… esc to cancel")
}
