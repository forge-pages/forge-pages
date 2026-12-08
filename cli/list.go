package cli

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
)

// list describes a `… list` command: fetch items, print them as JSON or as a table.
type list[T any] struct {
	use, short string
	picks      []argPick // positional arguments, picked when missing
	fetch      func(ctx context.Context, c *api.Client, args []string) ([]T, error)
	header     string // tab-separated column titles
	row        func(T) []string
}

func listCmd[T any](g *Globals, l list[T]) *cobra.Command {
	args := cobra.NoArgs
	if len(l.picks) > 0 {
		args = cobra.MaximumNArgs(len(l.picks))
	}
	return &cobra.Command{
		Use: l.use, Short: l.short, Args: args,
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, l.picks...)
			if err != nil {
				return err
			}
			c, err := g.client(true)
			if err != nil {
				return err
			}
			items, err := l.fetch(cmd.Context(), c, args)
			if err != nil {
				return err
			}
			g.emit(items, func(w io.Writer) {
				rows := make([][]string, len(items))
				for i, it := range items {
					rows[i] = l.row(it)
				}
				table(w, l.header, rows)
			})
			return nil
		},
	}
}

// projectList is a list of one project's items, picked by project name; fetch is a method
// expression such as (*api.Client).Previews.
func projectList[T any](l list[T], pick argPick, fetch func(c *api.Client, ctx context.Context, project string) ([]T, error)) list[T] {
	l.picks = []argPick{pick}
	l.fetch = func(ctx context.Context, c *api.Client, args []string) ([]T, error) { return fetch(c, ctx, args[0]) }
	return l
}
