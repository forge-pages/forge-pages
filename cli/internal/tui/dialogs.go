package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// dialog is shown over the current screen and gets every key until it closes itself (by
// setting m.dialog to nil).
type dialog interface {
	update(m *model, k tea.KeyMsg) tea.Cmd
	view(m *model) frame
}

// frame is a dialog's content.
type frame struct {
	body string // scrolls when it doesn't fit
	foot string // always in sight: the input and the keys
	line int    // the first body line to keep in sight; -1: the arrow keys scroll
	last int    // the last one with it
	fit  int    // how wide the longest URL is; see urlWidth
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

func (d *confirmDialog) view(*model) frame {
	return frame{body: d.text, foot: sKey.Render("y") + " yes   " + sKey.Render("n") + " no", line: -1}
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

func (d *inputDialog) view(m *model) frame {
	d.input.Width = max(m.dialogWidth()-lipgloss.Width(d.input.Prompt)-1, 1) // long values scroll sideways
	return frame{body: d.prompt, foot: d.input.View() + "\n\n" + sDim.Render("enter to continue, esc to cancel"), line: -1}
}

// option is one entry of a choice.
type option struct{ value, hint string }

// choices asks to pick one of the options, or any number of them with many. initial are the options
// chosen at first.
type choices struct {
	prompt  string
	options []option
	many    bool
	urls    bool // the hints are URLs: below their option, to be read and copied in full
	initial []string
}

// choiceDialog picks an action's input from a list. Several values are joined with commas.
type choiceDialog struct {
	choices
	p      *pending
	then   func(option) tea.Cmd // what choosing does instead of continuing p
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
		if d.then != nil {
			return d.then(d.options[d.cursor])
		}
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

func (d *choiceDialog) view(m *model) frame {
	const indent = "  "
	width, fit := 0, 0
	for _, o := range d.options {
		width = max(width, len(o.value))
		if d.urls {
			fit = max(fit, lipgloss.Width(indent+o.hint))
		}
	}
	textWidth, open := m.urlWidth(fit)
	lines := []string{d.prompt, ""}
	line, last := 0, 0
	for i, o := range d.options {
		cursor, value := indent, o.value
		if i == d.cursor {
			line = len(wrapLines(strings.Join(lines, "\n"), textWidth))
			cursor, value = sKey.Render("› "), sKey.Render(o.value)
		}
		if d.many {
			mark := "[ ] "
			if slices.Contains(d.picked, o.value) {
				mark = "[x] "
			}
			cursor += mark
		}
		text := cursor + value
		switch {
		case o.hint == "":
		case !d.urls:
			text += strings.Repeat(" ", width-len(o.value)+2) + sDim.Render(o.hint)
		case open:
			text += "\n" + urlLines(o.hint, textWidth)
		default:
			text += "\n" + indent + o.hint
		}
		lines = append(lines, text)
		if i == d.cursor {
			last = len(wrapLines(strings.Join(lines, "\n"), textWidth)) - 1
		}
	}
	help := "↑/↓ to choose, enter to continue, esc to cancel"
	if d.many {
		help = "↑/↓ to move, space to select, enter to continue, esc to cancel"
	}
	return frame{body: strings.Join(lines, "\n"), foot: sDim.Render(help), line: line, last: last, fit: fit}
}

// revealDialog shows a secret once (a new token, an invite command), or a guide. It opens by itself when
// an action finishes, so one key press meant for something else must not lose a secret: closing asks first.
type revealDialog struct {
	title, body string
	guide       bool // nothing secret in it
	asked       bool // whether it was saved
}

func (d *revealDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	switch {
	case d.guide:
		closeOnDismiss(m, k)
	case d.asked && k.String() == "y":
		m.dialog = nil
	default:
		d.asked = isDismiss(k)
	}
	return nil
}

func (d *revealDialog) view(*model) frame {
	foot := sDim.Render("This is shown only once. enter to close")
	switch {
	case d.guide:
		foot = sDim.Render("enter to close")
	case d.asked:
		foot = sWarn.Render("Saved it? It can't be shown again.") + "  " + sKey.Render("y") + " yes, close"
	}
	return frame{body: sTitle.Render(d.title) + "\n\n" + d.body, foot: foot, line: -1}
}

// urlDialog shows a URL that couldn't be opened.
type urlDialog struct {
	url string
	err error
}

func (d *urlDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	closeOnDismiss(m, k)
	return nil
}

func (d *urlDialog) view(m *model) frame {
	fit := lipgloss.Width(d.url)
	width, _ := m.urlWidth(fit)
	body := sTitle.Render("No browser opened. Open this page yourself:") + "\n\n" + urlLines(d.url, width) + "\n\n" + sDim.Render(d.err.Error())
	return frame{body: body, foot: sDim.Render("enter to close"), line: -1, fit: fit}
}

// helpDialog lists the keys.
type helpDialog struct{}

func (helpDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	closeOnDismiss(m, k)
	return nil
}

func (helpDialog) view(m *model) frame {
	return frame{body: helpText(m.current().def.actions), foot: sDim.Render("esc to close"), line: -1}
}

func isDismiss(k tea.KeyMsg) bool {
	return slices.Contains([]string{"enter", "esc", "q", "?"}, k.String())
}

func closeOnDismiss(m *model, k tea.KeyMsg) {
	if isDismiss(k) {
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

func (d *waitDialog) view(m *model) frame {
	return frame{body: sTitle.Render(d.title) + "\n\n" + d.text, foot: m.spinner.View() + sDim.Render(" waiting… esc to cancel"), line: -1}
}
