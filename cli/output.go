package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/forge-pages/forge-pages/cli/internal/format"
)

// Output rules: every command's result goes through emit or emitResult. With --json the result
// is printed as JSON (the API's response, as the server sent it); otherwise as text for people,
// which --quiet suppresses, except for a result's essential part (emitResult). Warnings go to
// stderr (warnf) and --quiet suppresses them too.

// noContent is the JSON result of an action the server answers without a body.
var noContent = struct{}{}

// emit prints a command's result: v as JSON with --json, otherwise human's text unless --quiet.
func (g *Globals) emit(v any, human func(w io.Writer)) {
	switch {
	case g.JSON:
		g.emitJSON(v)
	case !g.Quiet && human != nil:
		human(g.Stdout)
	}
}

// emitResult is emit for results that are needed even with --quiet: the deploy URL, or a secret
// that's shown only once (a new project token, an invite code). --quiet prints just essential, on
// a line of its own, so scripts can capture it.
func (g *Globals) emitResult(v any, essential string, human func(w io.Writer)) {
	if g.Quiet && !g.JSON {
		if essential != "" {
			fmt.Fprintln(g.Stdout, essential)
		}
		return
	}
	g.emit(v, human)
}

// printf prints text for people unless --quiet or --json (for commands without an API result).
func (g *Globals) printf(format string, args ...any) {
	if g.Quiet || g.JSON {
		return
	}
	fmt.Fprintf(g.Stdout, format, args...)
}

// warnf prints to stderr unless --quiet.
func (g *Globals) warnf(format string, args ...any) {
	if g.Quiet {
		return
	}
	fmt.Fprintf(g.Stderr, "warning: "+format+"\n", args...)
}

func (g *Globals) emitJSON(v any) {
	enc := json.NewEncoder(g.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// table writes tab-aligned columns.
func table(w io.Writer, header string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = format.Printable(c)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	_ = tw.Flush()
}

// lines writes one line per argument.
func lines(w io.Writer, ls ...string) {
	for _, l := range ls {
		fmt.Fprintln(w, l)
	}
}
