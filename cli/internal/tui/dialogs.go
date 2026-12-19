package tui

import (
	"context"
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

// revealDialog shows a secret once (a new token, an invite command).
type revealDialog struct{ title, body string }

func (d *revealDialog) update(m *model, k tea.KeyMsg) tea.Cmd {
	closeOnDismiss(m, k)
	return nil
}

func (d *revealDialog) view(*model) string {
	return sTitle.Render(d.title) + "\n\n" + d.body + "\n\n" + sDim.Render("This is shown only once. enter to close")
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
