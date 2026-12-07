// Package picker asks the user to choose one of several values on the terminal: a small
// Bubble Tea program that filters as you type, rendered inline (no alternate screen) on stderr.
// Without a terminal it falls back to a numbered list.
package picker

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/forge-pages/forge-pages/cli/internal/format"
)

// Choice is one selectable value: Value is the result, Label is shown next to it.
type Choice struct {
	Value string
	Label string
}

// ErrAborted means the user cancelled.
var ErrAborted = errors.New("aborted")

// rows is how many choices are visible at once.
const rows = 10

// Choose shows the picker on out (a terminal) reading keys from in, and returns the chosen value.
// When in isn't a terminal it asks for a number instead (see Numbered).
func Choose(in io.Reader, out io.Writer, prompt string, choices []Choice) (string, error) {
	if f, ok := in.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
		return Numbered(in, out, prompt, choices)
	}
	final, err := tea.NewProgram(New(prompt, choices), tea.WithInput(in), tea.WithOutput(out)).Run()
	if err != nil {
		return "", err
	}
	m := final.(*Model)
	if m.state != chosen {
		return "", ErrAborted
	}
	fmt.Fprintf(out, "%s: %s\n", prompt, m.Selected().Value)
	return m.Selected().Value, nil
}

// Numbered lists the choices with numbers and reads one line with the number.
func Numbered(in io.Reader, out io.Writer, prompt string, choices []Choice) (string, error) {
	for i, c := range choices {
		fmt.Fprintf(out, "%3d) %s  %s\n", i+1, c.Value, c.Label)
	}
	fmt.Fprintf(out, "%s [1-%d]: ", prompt, len(choices))
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		if errors.Is(err, io.EOF) {
			return "", ErrAborted
		}
		return "", fmt.Errorf("reading the selection: %w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(choices) {
		return "", fmt.Errorf("invalid selection %q", strings.TrimSpace(line))
	}
	return choices[n-1].Value, nil
}

type state int

const (
	choosing state = iota
	chosen
	aborted
)

// Model is the picker's Bubble Tea model.
type Model struct {
	prompt   string
	all      []Choice
	filter   []rune
	matches  []int // indexes into all
	cursor   int   // index into matches
	offset   int   // first visible match
	valueLen int
	width    int
	state    state
}

// New returns a picker over choices.
func New(prompt string, choices []Choice) *Model {
	m := &Model{prompt: prompt, all: choices, width: 80}
	for _, c := range choices {
		m.valueLen = max(m.valueLen, utf8.RuneCountInString(c.Value))
	}
	m.refilter()
	return m
}

// Selected is the choice under the cursor; only valid while something matches.
func (m *Model) Selected() Choice { return m.all[m.matches[m.cursor]] }

func (m *Model) refilter() {
	m.matches = m.matches[:0]
	for i, c := range m.all {
		if format.Match(string(m.filter), c.Value, c.Label) {
			m.matches = append(m.matches, i)
		}
	}
	m.cursor, m.offset = 0, 0
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// Update implements tea.Model: type to filter; ↑/↓ (also ctrl+p/ctrl+k, ctrl+n/tab) move; enter
// chooses; backspace deletes, ctrl+u clears the filter; esc, ctrl+c and ctrl+d cancel.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 10 {
			m.width = msg.Width
		}
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC, tea.KeyCtrlD:
			m.state = aborted
			return m, tea.Quit
		case tea.KeyEnter:
			if len(m.matches) > 0 {
				m.state = chosen
				return m, tea.Quit
			}
		case tea.KeyUp, tea.KeyCtrlP, tea.KeyCtrlK:
			if len(m.matches) > 0 {
				m.cursor = (m.cursor - 1 + len(m.matches)) % len(m.matches)
			}
		case tea.KeyDown, tea.KeyCtrlN, tea.KeyTab:
			if len(m.matches) > 0 {
				m.cursor = (m.cursor + 1) % len(m.matches)
			}
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(m.filter) > 0 {
				m.filter = m.filter[:len(m.filter)-1]
				m.refilter()
			}
		case tea.KeyCtrlU:
			m.filter = nil
			m.refilter()
		case tea.KeyRunes, tea.KeySpace:
			for _, r := range msg.Runes {
				if unicode.IsPrint(r) {
					m.filter = append(m.filter, r)
				}
			}
			m.refilter()
		}
		// Keep the cursor inside the visible window.
		if m.cursor < m.offset {
			m.offset = m.cursor
		}
		if m.cursor >= m.offset+rows {
			m.offset = m.cursor - rows + 1
		}
	}
	return m, nil
}

// View implements tea.Model. Once done it renders nothing, which clears the picker.
func (m *Model) View() string {
	if m.state != choosing {
		return ""
	}
	return strings.Join(m.lines(), "\n")
}

func (m *Model) lines() []string {
	lines := []string{fmt.Sprintf("\x1b[1m? %s:\x1b[0m %s\x1b[2m%s\x1b[0m", m.prompt, string(m.filter), m.help())}
	if len(m.matches) == 0 {
		return append(lines, "  \x1b[2m(no matches)\x1b[0m")
	}
	end := min(m.offset+rows, len(m.matches))
	for i := m.offset; i < end; i++ {
		c := m.all[m.matches[i]]
		text := format.Truncate(fmt.Sprintf("%-*s  %s", m.valueLen, c.Value, c.Label), m.width-3)
		if i == m.cursor {
			lines = append(lines, "\x1b[36m❯ "+text+"\x1b[0m")
		} else {
			lines = append(lines, "  "+text)
		}
	}
	if len(m.matches) > rows {
		lines = append(lines, fmt.Sprintf("  \x1b[2m%d/%d\x1b[0m", m.cursor+1, len(m.matches)))
	}
	return lines
}

func (m *Model) help() string {
	if len(m.filter) > 0 {
		return ""
	}
	return "  (type to filter, ↑/↓, enter; esc to cancel)"
}
