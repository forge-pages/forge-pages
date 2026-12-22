package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// maxPageSize is the largest page the server returns (ADR-0016).
const maxPageSize = 100

// ListOptions say which rows of a collection to fetch. The zero value fetches all of them; with a Page
// or a Size it is that one page.
type ListOptions struct {
	Page, Size                                    int
	Search, Sort, Order, Forge, Namespace, Access string
	Hostname                                      string // one certificate, by its exact name
	Eligible                                      bool   // only repositories that can be registered
}

// List is what a collection answered with.
type List[T any] struct {
	Items    []T
	Total    int      // matching rows on every page
	Failures []string // forges that couldn't be asked, so their rows are missing
}

func collect[T any](ctx context.Context, c *Client, opts ListOptions, request *http.Request, buildErr error) (List[T], error) {
	if buildErr != nil {
		return List[T]{}, buildErr
	}
	u := request.URL
	q := u.Query()
	for k, v := range map[string]string{"q": opts.Search, "sort": opts.Sort, "order": opts.Order, "forge": opts.Forge, "namespace": opts.Namespace, "access": opts.Access, "hostname": opts.Hostname} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if opts.Eligible {
		q.Set("eligible", "true")
	}
	single := opts.Page != 0 || opts.Size != 0
	switch {
	case opts.Size != 0:
		q.Set("page_size", strconv.Itoa(opts.Size))
	case !single:
		q.Set("page_size", strconv.Itoa(maxPageSize)) // fewest requests for a full traversal
	}
	out := List[T]{Items: []T{}}
	for n := max(opts.Page, 1); ; n++ {
		if n != 1 {
			q.Set("page", strconv.Itoa(n))
		}
		u.RawQuery = q.Encode()
		p, err := execute[apitypes.Page[T]](ctx, c, request, nil)
		if err != nil {
			return List[T]{}, fmt.Errorf("page %d: %w", n, err)
		}
		if p.Page != n || p.PageSize < 1 || p.PageSize > maxPageSize || p.Items == nil || p.Total < 0 {
			return List[T]{}, fmt.Errorf("invalid collection response for page %d", n)
		}
		out.Total, out.Failures = p.Total, p.Failures
		out.Items = append(out.Items, p.Items...)
		if single || len(p.Items) == 0 || n*p.PageSize >= p.Total {
			return out, nil
		}
	}
}

func (c *Client) Members(ctx context.Context, ns string, opts ListOptions) (List[apitypes.NamespaceMember], error) {
	request, buildErr := wire.NewListMembersRequest(c.server, &wire.ListMembersParams{Namespace: ns})
	return collect[apitypes.NamespaceMember](ctx, c, opts, request, buildErr)
}

func (c *Client) Sessions(ctx context.Context, opts ListOptions) (List[wire.Session], error) {
	request, buildErr := wire.NewListSessionsRequest(c.server, nil)
	return collect[wire.Session](ctx, c, opts, request, buildErr)
}

func (c *Client) RevokeSession(ctx context.Context, id string) error {
	request, err := wire.NewRevokeSessionRequest(c.server, id, nil)
	return c.sendEmpty(ctx, request, err)
}

func (c *Client) RevokeOthers(ctx context.Context) error {
	request, err := wire.NewRevokeOthersRequest(c.server, &wire.RevokeOthersParams{ExceptCurrent: true})
	return c.sendEmpty(ctx, request, err)
}

func (c *Client) RevokeAll(ctx context.Context, id int64) error {
	request, err := wire.NewRevokeAllRequest(c.server, id, nil)
	return c.sendEmpty(ctx, request, err)
}

func (c *Client) UserImpact(ctx context.Context, id int64, opts ListOptions) (List[wire.Impact], error) {
	request, buildErr := wire.NewUserImpactRequest(c.server, id, nil)
	return collect[wire.Impact](ctx, c, opts, request, buildErr)
}

// NamespaceImpact lists the projects you can see that disabling a namespace affects.
func (c *Client) NamespaceImpact(ctx context.Context, ns string, opts ListOptions) (List[wire.Impact], error) {
	request, buildErr := wire.NewNamespaceImpactRequest(c.server, &wire.NamespaceImpactParams{Namespace: strings.Trim(ns, "/")})
	return collect[wire.Impact](ctx, c, opts, request, buildErr)
}

func (c *Client) Repositories(ctx context.Context, opts ListOptions) (List[wire.Repository], error) {
	request, buildErr := wire.NewListRepositoriesRequest(c.server, nil)
	return collect[wire.Repository](ctx, c, opts, request, buildErr)
}
