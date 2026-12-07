package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/cienv"
	"github.com/forge-pages/forge-pages/cli/internal/picker"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// Choice is one selectable value: Value becomes the argument, Label is shown next to it.
type Choice = picker.Choice

// errAborted means the user cancelled a prompt or declined a confirmation.
var errAborted = picker.ErrAborted

// interactive reports whether prompts can be shown: not --json, not CI, and a terminal on stdin
// and stderr (or an injected Choose).
func (g *Globals) interactive() bool {
	if g.JSON || cienv.Detect(g.Getenv).Name != cienv.None {
		return false
	}
	if g.Choose != nil {
		return true
	}
	in, ok := g.Stdin.(*os.File)
	errOut, ok2 := g.Stderr.(*os.File)
	return ok && ok2 && term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(errOut.Fd()))
}

// prompter reads answers from stdin, one line at a time, prompting on stderr.
type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// prompts is the run's prompter; one buffered reader serves every prompt of the run.
func (g *Globals) prompts() *prompter {
	if g.prompt == nil {
		g.prompt = &prompter{in: bufio.NewReader(g.Stdin), out: g.Stderr}
	}
	return g.prompt
}

// line asks for one line of input. End of input without an answer is errAborted.
func (p *prompter) line(prompt string) (string, error) {
	fmt.Fprint(p.out, prompt)
	s, err := p.in.ReadString('\n')
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		if errors.Is(err, io.EOF) {
			return "", errAborted
		}
		return "", fmt.Errorf("reading input: %w", err)
	}
	return strings.TrimSpace(s), nil
}

// confirm asks a yes/no question; anything but y/yes, or no answer, is errAborted.
func (g *Globals) confirm(yes bool, question string) error {
	if yes {
		return nil
	}
	answer, err := g.prompts().line(question + " [y/N] ")
	if err != nil {
		return err
	}
	if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
		return errAborted
	}
	return nil
}

// choose asks the user to pick one of choices.
func (g *Globals) choose(prompt string, choices []Choice) (string, error) {
	if g.Choose != nil {
		return g.Choose(prompt, choices)
	}
	return picker.Choose(g.Stdin, g.Stderr, prompt, choices)
}

// ---- positional arguments picked when missing ----

// argPick describes a positional argument that can be chosen interactively when it's missing.
type argPick struct {
	Name string // shown in prompts and errors, e.g. "project"
	// Choices lists the candidates; prev holds the arguments resolved so far. nil: the argument
	// can't be picked, only typed.
	Choices func(cmd *cobra.Command, c *api.Client, prev []string) ([]Choice, error)
	// Hint is appended to the "missing argument" error in non-interactive use.
	Hint string
}

// resolveArgs fills missing positional arguments by asking the user to pick, or fails with a
// helpful error when that's not possible.
func (g *Globals) resolveArgs(cmd *cobra.Command, args []string, picks ...argPick) ([]string, error) {
	var c *api.Client
	for i := len(args); i < len(picks); i++ {
		p := picks[i]
		if p.Choices == nil || !g.interactive() {
			return nil, missingArg(cmd, p)
		}
		if c == nil {
			var err error
			if c, err = g.client(true); err != nil {
				return nil, err
			}
		}
		choices, err := p.Choices(cmd, c, args)
		if err != nil {
			return nil, err
		}
		if len(choices) == 0 {
			return nil, apierr.New("nothing_to_select", "there is no %s to choose from", p.Name)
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
	e := apierr.New("missing_argument", "missing <%s>", p.Name)
	hint := "Usage: " + cmd.UseLine()
	if p.Hint != "" {
		hint += "\n" + p.Hint
	}
	return e.WithHint("%s", hint)
}
