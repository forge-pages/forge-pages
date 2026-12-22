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

type ListOptions struct {
	Page, Size, Total                             int
	Search, Sort, Order, Forge, Namespace, Access string
	Hostname                                      string // one certificate, by its exact name
	Eligible                                      bool
	Failures                                      []string
}
type optionsKey struct{}

// WithListOptions scopes pagination to one screen load or list invocation.
func WithListOptions(ctx context.Context, o *ListOptions) context.Context {
	return context.WithValue(ctx, optionsKey{}, o)
}

func collect[T any](ctx context.Context, c *Client, request *http.Request, buildErr error) ([]T, error) {
	if buildErr != nil {
		return nil, buildErr
	}
	opts, _ := ctx.Value(optionsKey{}).(*ListOptions)
	if opts == nil {
		opts = &ListOptions{}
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
	out := []T{}
	for n := max(opts.Page, 1); ; n++ {
		if n != 1 {
			q.Set("page", strconv.Itoa(n))
		}
		u.RawQuery = q.Encode()
		p, err := execute[apitypes.Page[T]](ctx, c, request, nil)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", n, err)
		}
		if p.Page != n || p.PageSize < 1 || p.PageSize > maxPageSize || p.Items == nil || p.Total < 0 {
			return nil, fmt.Errorf("invalid collection response for page %d", n)
		}
		opts.Total = p.Total
		opts.Failures = p.Failures
		out = append(out, p.Items...)
		if single || len(p.Items) == 0 || n*p.PageSize >= p.Total {
			return out, nil
		}
	}
}

func (c *Client) Members(ctx context.Context, ns string) ([]apitypes.NamespaceMember, error) {
	request, buildErr := wire.NewListMembersRequest(c.server, &wire.ListMembersParams{Namespace: ns})
	return collect[apitypes.NamespaceMember](ctx, c, request, buildErr)
}

func (c *Client) Sessions(ctx context.Context) ([]wire.Session, error) {
	request, buildErr := wire.NewListSessionsRequest(c.server, nil)
	return collect[wire.Session](ctx, c, request, buildErr)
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

func (c *Client) UserImpact(ctx context.Context, id int64) ([]wire.Impact, error) {
	request, buildErr := wire.NewUserImpactRequest(c.server, id, nil)
	return collect[wire.Impact](ctx, c, request, buildErr)
}

// NamespaceImpact lists the projects you can see that disabling a namespace affects.
func (c *Client) NamespaceImpact(ctx context.Context, ns string) ([]wire.Impact, error) {
	request, buildErr := wire.NewNamespaceImpactRequest(c.server, &wire.NamespaceImpactParams{Namespace: strings.Trim(ns, "/")})
	return collect[wire.Impact](ctx, c, request, buildErr)
}

func (c *Client) Repositories(ctx context.Context) ([]wire.Repository, error) {
	request, buildErr := wire.NewListRepositoriesRequest(c.server, nil)
	return collect[wire.Repository](ctx, c, request, buildErr)
}
