package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/table"
)

// keyMap holds every global key binding; the footer and the help dialog are generated from it.
// Screens add their actions' keys (action.binding).
type keyMap struct {
	table table.KeyMap

	enter, browse, links, refresh, filter key.Binding
	nextTab, prevTab, tabN, back          key.Binding
	prevPage, nextPage                    key.Binding
	help, quit, forceQuit                 key.Binding
}

var keys = keyMap{
	table: table.KeyMap{
		LineUp:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		LineDown:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		PageUp:       key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "page up")),
		PageDown:     key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "page down")),
		HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u", "half page up")),
		HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "half page down")),
		GotoTop:      key.NewBinding(key.WithKeys("home"), key.WithHelp("home", "first row")),
		GotoBottom:   key.NewBinding(key.WithKeys("end"), key.WithHelp("end", "last row")),
	},
	enter:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
	browse:    key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "open link")),
	links:     key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "links")),
	refresh:   key.NewBinding(key.WithKeys("r", "ctrl+r"), key.WithHelp("r", "refresh")),
	filter:    key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
	nextTab:   key.NewBinding(key.WithKeys("tab", "right", "l"), key.WithHelp("tab →/l", "next tab")),
	prevTab:   key.NewBinding(key.WithKeys("shift+tab", "left", "h"), key.WithHelp("⇧tab ←/h", "previous tab")),
	tabN:      key.NewBinding(key.WithKeys("1", "2", "3", "4", "5", "6", "7", "8", "9"), key.WithHelp("1-9", "go to tab")),
	prevPage:  key.NewBinding(key.WithKeys("["), key.WithHelp("[", "previous page")),
	nextPage:  key.NewBinding(key.WithKeys("]"), key.WithHelp("]", "next page")),
	back:      key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
	help:      key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
	quit:      key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
	forceQuit: key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit")),
}

// global lists the bindings the help dialog explains, in order.
func (k keyMap) global() []key.Binding {
	return []key.Binding{
		k.table.LineUp, k.table.LineDown, k.table.PageUp, k.table.PageDown,
		k.nextTab, k.prevTab, k.tabN, k.enter,
		k.back, k.filter, k.browse, k.links, k.refresh,
		k.prevPage, k.nextPage, k.quit, k.forceQuit,
	}
}

// shortKey is the key shown for a binding in the footer: its first key.
func shortKey(b key.Binding) string { return b.Keys()[0] }

// shortHelp is what a binding does, for the footer.
func shortHelp(b key.Binding) string { return b.Help().Desc }

// helpText is the help dialog: the global keys, then the current screen's actions.
func helpText(actions []action) string {
	lines := []string{sTitle.Render("Keys"), ""}
	global := keys.global()
	for i, b := range global {
		// An action on this screen can take a global key (r), which keeps its other ones (ctrl+r).
		if free := freeKeys(b, actions); len(free) < len(b.Keys()) && len(free) > 0 {
			global[i] = key.NewBinding(key.WithKeys(free...), key.WithHelp(free[0], b.Help().Desc))
		}
	}
	lines = append(lines, helpColumns(global, 10, 20)...)
	if len(actions) > 0 {
		bs := make([]key.Binding, len(actions))
		for i, a := range actions {
			bs[i] = a.binding()
		}
		lines = append(lines, "", sTitle.Render("On this screen"), "")
		lines = append(lines, helpColumns(bs, 3, 27)...)
	}
	return strings.Join(lines, "\n")
}

// freeKeys are a global binding's keys that none of the actions use.
func freeKeys(b key.Binding, actions []action) []string {
	var free []string
	for _, k := range b.Keys() {
		if !slices.ContainsFunc(actions, func(a action) bool { return a.key == k }) {
			free = append(free, k)
		}
	}
	return free
}

// helpColumns lays bindings out two per line, in columns of the given widths.
func helpColumns(bs []key.Binding, keyWidth, helpWidth int) []string {
	var lines []string
	for i := 0; i < len(bs); i += 2 {
		l := fmt.Sprintf("%-*s %-*s", keyWidth, bs[i].Help().Key, helpWidth, bs[i].Help().Desc)
		if i+1 < len(bs) {
			l += fmt.Sprintf(" %-*s %s", keyWidth, bs[i+1].Help().Key, bs[i+1].Help().Desc)
		}
		lines = append(lines, strings.TrimRight(l, " "))
	}
	return lines
}
