package picker

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func press(m *Model, keys ...tea.KeyMsg) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		_, cmd = m.Update(k)
	}
	return cmd
}

func typed(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var (
	up    = tea.KeyMsg{Type: tea.KeyUp}
	down  = tea.KeyMsg{Type: tea.KeyDown}
	enter = tea.KeyMsg{Type: tea.KeyEnter}
	bs    = tea.KeyMsg{Type: tea.KeyBackspace}
	ctrlU = tea.KeyMsg{Type: tea.KeyCtrlU}
)

func TestPickerFilterAndMove(t *testing.T) {
	m := New("Select a project", []Choice{
		{Value: "docs-acme", Label: "fakeforge/acme/docs"},
		{Value: "spa-acme", Label: "fakeforge/acme/spa"},
		{Value: "blog-alice", Label: "fakeforge/alice/blog"},
	})
	press(m, down, down, down) // wraps around
	if m.Selected().Value != "docs-acme" {
		t.Fatalf("cursor wrap: %q", m.Selected().Value)
	}
	press(m, up, tea.KeyMsg{Type: tea.KeyCtrlN}, tea.KeyMsg{Type: tea.KeyTab}, tea.KeyMsg{Type: tea.KeyCtrlP}, tea.KeyMsg{Type: tea.KeyCtrlK})
	if m.Selected().Value != "blog-alice" {
		t.Fatalf("alternative keys: %q", m.Selected().Value)
	}
	press(m, typed("acme"), tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, typed("spa")) // all terms must match
	if len(m.matches) != 1 || m.Selected().Value != "spa-acme" {
		t.Fatalf("filter: %+v", m.matches)
	}
	press(m, typed("x"))
	if cmd := press(m, enter); len(m.matches) != 0 || cmd != nil || m.state != choosing {
		t.Fatal("enter with no matches must not select")
	}
	press(m, bs, ctrlU, typed("alice"))
	if cmd := press(m, enter); cmd == nil || m.state != chosen || m.Selected().Value != "blog-alice" {
		t.Fatalf("select: %v %q", m.state, m.Selected().Value)
	}
	if m.View() != "" {
		t.Fatal("a finished picker must clear itself")
	}
	for _, k := range []tea.KeyType{tea.KeyEsc, tea.KeyCtrlC, tea.KeyCtrlD} {
		m := New("p", []Choice{{Value: "a"}})
		if cmd := press(m, tea.KeyMsg{Type: k}); cmd == nil || m.state != aborted {
			t.Fatalf("%v must abort", k)
		}
	}
}

func TestPickerViewScrollsAndTruncates(t *testing.T) {
	var cs []Choice
	for i := range 25 {
		cs = append(cs, Choice{Value: strings.Repeat("x", i+1), Label: strings.Repeat("label ", 20)})
	}
	m := New("Pick", cs)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	for range 15 {
		press(m, down)
	}
	v := strings.Split(m.View(), "\n")
	if len(v) != 1+rows+1 || !strings.Contains(v[len(v)-1], "16/25") {
		t.Fatalf("view: %q", v)
	}
	if !strings.Contains(m.View(), "❯ "+strings.Repeat("x", 16)) {
		t.Fatal("cursor row not visible")
	}
	for _, l := range v[1 : len(v)-1] {
		if n := lipgloss.Width(l); n > 40 {
			t.Fatalf("line wider than the terminal (%d): %q", n, l)
		}
	}
}

func TestNumbered(t *testing.T) {
	cs := []Choice{{Value: "a"}, {Value: "b"}}
	var out strings.Builder
	if v, err := Numbered(strings.NewReader("2\n"), &out, "Pick", cs); err != nil || v != "b" {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := Numbered(strings.NewReader("9\n"), &out, "Pick", cs); err == nil {
		t.Fatal("out of range accepted")
	}
	if _, err := Numbered(strings.NewReader(""), &out, "Pick", cs); !errors.Is(err, ErrAborted) {
		t.Fatalf("no input: %v", err)
	}
}

func TestChooseWithoutTerminal(t *testing.T) {
	var out strings.Builder
	if v, err := Choose(strings.NewReader("1\n"), &out, "Pick", []Choice{{Value: "a"}}); err != nil || v != "a" {
		t.Fatalf("%q %v", v, err)
	}
}
