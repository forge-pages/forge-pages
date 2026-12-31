package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
)

// list describes a `… list` command: fetch items, print them as JSON or as a table.
type list[T any] struct {
	use, short     string
	projectFilters bool
	picks          []argPick // positional arguments, picked when missing
	optional       int       // how many more arguments fetch takes; they can be left out
	fetch          func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[T], error)
	header         string // tab-separated column titles
	row            func(T) []string
}

func listCmd[T any](g *Globals, l list[T]) *cobra.Command {
	args := cobra.NoArgs
	if n := len(l.picks) + l.optional; n > 0 {
		args = cobra.MaximumNArgs(n)
	}
	var opts api.ListOptions
	cmd := &cobra.Command{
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
			if err := validateList(cmd, opts); err != nil {
				return err
			}
			found, err := l.fetch(cmd.Context(), c, args, opts)
			if err != nil {
				return err
			}
			g.emit(found.Items, func(w io.Writer) {
				rows := make([][]string, len(found.Items))
				for i, it := range found.Items {
					rows[i] = l.row(it)
				}
				table(w, l.header, rows)
			})
			return nil
		},
	}
	listFlags(cmd, &opts)
	if l.projectFilters {
		cmd.Flags().StringVar(&opts.Forge, "forge", "", "filter by forge host")
		cmd.Flags().StringVar(&opts.Namespace, "namespace", "", "filter by host/namespace")
		cmd.Flags().StringVar(&opts.Access, "access", "", "filter by effective production access")
	}
	return cmd
}

func listFlags(cmd *cobra.Command, o *api.ListOptions) {
	f := cmd.Flags()
	f.IntVar(&o.Page, "page", 0, "return one page (starts at 1)")
	f.IntVar(&o.Size, "page-size", 0, "return one page of 1–100 items")
	f.StringVar(&o.Search, "search", "", "search visible rows")
	f.StringVar(&o.Sort, "sort", "", "server sort field")
	f.StringVar(&o.Order, "order", "", "asc or desc")
}

func validateList(cmd *cobra.Command, o api.ListOptions) error {
	if cmd.Flags().Changed("page") && o.Page < 1 || cmd.Flags().Changed("page-size") && (o.Size < 1 || o.Size > 100) {
		return fmt.Errorf("invalid page or page size")
	}
	return nil
}

// projectList is a list of one project's items, picked by project name; fetch is a method
// expression such as (*api.Client).Previews.
func projectList[T any](l list[T], pick argPick, fetch func(c *api.Client, ctx context.Context, project string, opts api.ListOptions) (api.List[T], error)) list[T] {
	l.picks = []argPick{pick}
	l.fetch = func(ctx context.Context, c *api.Client, args []string, opts api.ListOptions) (api.List[T], error) {
		return fetch(c, ctx, args[0], opts)
	}
	return l
}
