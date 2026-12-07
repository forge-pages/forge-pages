package cli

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

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// Choice is one selectable value: Value becomes the argument, Label is shown next to it.
type Choice struct {
	Value string
	Label string
}

// argPick describes a positional argument that can be chosen interactively when it's missing.
type argPick struct {
	Name string // shown in prompts and errors, e.g. "project"
	// Choices lists the candidates; prev holds the arguments resolved so far.
	Choices func(cmd *cobra.Command, prev []string) ([]Choice, error)
	// Hint is appended to the "missing argument" error in non-interactive use.
	Hint string
}

var errAborted = errors.New("aborted")

// interactive reports whether prompts can be shown: a terminal on stdin and stderr, no --json, not CI.
func (g *Globals) interactive() bool {
	if g.JSON || g.env("CI") != "" || cienv.Detect(g.Getenv).Name != cienv.None {
		return false
	}
	if g.Interactive != nil {
		return *g.Interactive
	}
	f, ok := g.Stderr.(*os.File)
	return ok && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(f.Fd()))
}

// resolveArgs fills missing positional arguments by asking the user to pick, or fails with a helpful
// error when that's not possible.
func (g *Globals) resolveArgs(cmd *cobra.Command, args []string, picks ...argPick) ([]string, error) {
	for i := len(args); i < len(picks); i++ {
		p := picks[i]
		if p.Choices == nil || !g.interactive() {
			return nil, missingArg(cmd, p)
		}
		choices, err := p.Choices(cmd, args)
		if err != nil {
			return nil, err
		}
		if len(choices) == 0 {
			return nil, apierr.BadRequest("nothing_to_select", "there is no %s to choose from", p.Name)
		}
		v, err := g.choose("Select a "+p.Name, choices)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	return args, nil
}

func missingArg(cmd *cobra.Command, p argPick) error {
	e := apierr.BadRequest("missing_argument", "missing <%s>", p.Name)
	hint := "Usage: " + cmd.UseLine()
	if p.Hint != "" {
		hint += "\n" + p.Hint
	}
	return e.WithHint("%s", hint)
}

// choose shows a picker on the terminal and returns the chosen value.
func (g *Globals) choose(prompt string, choices []Choice) (string, error) {
	if g.Choose != nil {
		return g.Choose(prompt, choices)
	}
	out := g.Stderr
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return chooseNumbered(os.Stdin, out, prompt, choices)
	}
	defer func() { _ = term.Restore(fd, state) }()
	width := 80
	if f, ok := out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 10 {
			width = w
		}
	}
	m := newPicker(prompt, choices)
	r := &terminal{out: out}
	r.draw(m.view(width))
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			r.clear()
			return "", err
		}
		for _, k := range parseKeys(buf[:n]) {
			switch m.handle(k) {
			case pickDone:
				r.clear()
				fmt.Fprintf(out, "%s: %s\r\n", prompt, m.selected().Value)
				return m.selected().Value, nil
			case pickAbort:
				r.clear()
				return "", errAborted
			}
		}
		r.draw(m.view(width))
	}
}

// chooseNumbered is the fallback when the terminal can't be put into raw mode.
func chooseNumbered(in io.Reader, out io.Writer, prompt string, choices []Choice) (string, error) {
	for i, c := range choices {
		fmt.Fprintf(out, "%3d) %s  %s\n", i+1, c.Value, c.Label)
	}
	fmt.Fprintf(out, "%s [1-%d]: ", prompt, len(choices))
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return "", errAborted
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(choices) {
		return "", fmt.Errorf("invalid selection %q", strings.TrimSpace(line))
	}
	return choices[n-1].Value, nil
}

// ---- picker model (no I/O, unit-tested) ----

type key struct {
	r    rune // printable character, or 0
	name string
}

const (
	keyUp        = "up"
	keyDown      = "down"
	keyEnter     = "enter"
	keyBackspace = "backspace"
	keyAbort     = "abort"
	keyClear     = "clear"
)

// parseKeys decodes raw terminal input into keys.
func parseKeys(b []byte) []key {
	var keys []key
	for len(b) > 0 {
		switch {
		case len(b) >= 3 && b[0] == 0x1b && (b[1] == '[' || b[1] == 'O') && (b[2] == 'A' || b[2] == 'B'):
			if b[2] == 'A' {
				keys = append(keys, key{name: keyUp})
			} else {
				keys = append(keys, key{name: keyDown})
			}
			b = b[3:]
		case len(b) >= 3 && b[0] == 0x1b && b[1] == '[':
			// Another escape sequence (arrows left/right, Home, …): skip it.
			i := 2
			for i < len(b) && (b[i] < 0x40 || b[i] > 0x7e) {
				i++
			}
			b = b[min(i+1, len(b)):]
		case b[0] == 0x1b, b[0] == 3, b[0] == 4: // Esc, Ctrl-C, Ctrl-D
			keys = append(keys, key{name: keyAbort})
			b = b[1:]
		case b[0] == '\r' || b[0] == '\n':
			keys = append(keys, key{name: keyEnter})
			b = b[1:]
		case b[0] == 0x7f || b[0] == 8:
			keys = append(keys, key{name: keyBackspace})
			b = b[1:]
		case b[0] == 16 || b[0] == 11: // Ctrl-P, Ctrl-K
			keys = append(keys, key{name: keyUp})
			b = b[1:]
		case b[0] == 14 || b[0] == 9: // Ctrl-N, Tab
			keys = append(keys, key{name: keyDown})
			b = b[1:]
		case b[0] == 21: // Ctrl-U
			keys = append(keys, key{name: keyClear})
			b = b[1:]
		default:
			r, size := utf8.DecodeRune(b)
			if unicode.IsPrint(r) {
				keys = append(keys, key{r: r})
			}
			b = b[size:]
		}
	}
	return keys
}

type pickResult int

const (
	pickContinue pickResult = iota
	pickDone
	pickAbort
)

const pickerRows = 10

type picker struct {
	prompt   string
	all      []Choice
	filter   []rune
	matches  []int // indexes into all
	cursor   int   // index into matches
	offset   int   // first visible match
	valueLen int
}

func newPicker(prompt string, choices []Choice) *picker {
	p := &picker{prompt: prompt, all: choices}
	for _, c := range choices {
		p.valueLen = max(p.valueLen, utf8.RuneCountInString(c.Value))
	}
	p.refilter()
	return p
}

func (p *picker) refilter() {
	terms := strings.Fields(strings.ToLower(string(p.filter)))
	p.matches = p.matches[:0]
	for i, c := range p.all {
		hay := strings.ToLower(c.Value + " " + c.Label)
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			p.matches = append(p.matches, i)
		}
	}
	p.cursor, p.offset = 0, 0
}

func (p *picker) selected() Choice { return p.all[p.matches[p.cursor]] }

func (p *picker) handle(k key) pickResult {
	switch k.name {
	case keyAbort:
		return pickAbort
	case keyEnter:
		if len(p.matches) > 0 {
			return pickDone
		}
	case keyUp:
		if len(p.matches) > 0 {
			p.cursor = (p.cursor - 1 + len(p.matches)) % len(p.matches)
		}
	case keyDown:
		if len(p.matches) > 0 {
			p.cursor = (p.cursor + 1) % len(p.matches)
		}
	case keyBackspace:
		if len(p.filter) > 0 {
			p.filter = p.filter[:len(p.filter)-1]
			p.refilter()
		}
	case keyClear:
		p.filter = nil
		p.refilter()
	case "":
		if k.r != 0 {
			p.filter = append(p.filter, k.r)
			p.refilter()
		}
	}
	// Keep the cursor inside the visible window.
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+pickerRows {
		p.offset = p.cursor - pickerRows + 1
	}
	return pickContinue
}

// view renders the picker as lines no wider than width.
func (p *picker) view(width int) []string {
	lines := []string{fmt.Sprintf("\x1b[1m? %s:\x1b[0m %s\x1b[2m%s\x1b[0m", p.prompt, string(p.filter), p.help())}
	if len(p.matches) == 0 {
		return append(lines, "  \x1b[2m(no matches)\x1b[0m")
	}
	end := min(p.offset+pickerRows, len(p.matches))
	for i := p.offset; i < end; i++ {
		c := p.all[p.matches[i]]
		text := truncate(fmt.Sprintf("%-*s  %s", p.valueLen, c.Value, c.Label), width-3)
		if i == p.cursor {
			lines = append(lines, "\x1b[36m❯ "+text+"\x1b[0m")
		} else {
			lines = append(lines, "  "+text)
		}
	}
	if len(p.matches) > pickerRows {
		lines = append(lines, fmt.Sprintf("  \x1b[2m%d/%d\x1b[0m", p.cursor+1, len(p.matches)))
	}
	return lines
}

func (p *picker) help() string {
	if len(p.filter) > 0 {
		return ""
	}
	return "  (type to filter, ↑/↓, enter; esc to cancel)"
}

func truncate(s string, width int) string {
	if width < 1 || utf8.RuneCountInString(s) <= width {
		return s
	}
	r := []rune(s)
	return string(r[:width-1]) + "…"
}

// terminal redraws a block of lines in place (raw mode: lines end in \r\n).
type terminal struct {
	out   io.Writer
	lines int
}

func (t *terminal) draw(lines []string) {
	t.clear()
	fmt.Fprint(t.out, "\x1b[?25l"+strings.Join(lines, "\r\n")+"\r\n")
	t.lines = len(lines)
}

func (t *terminal) clear() {
	if t.lines > 0 {
		fmt.Fprintf(t.out, "\x1b[%dA", t.lines)
	}
	fmt.Fprint(t.out, "\r\x1b[J\x1b[?25h")
	t.lines = 0
}
