package forge

import (
	"context"
	"fmt"
)

// Discovery is optional for custom forge implementations. Manual registration remains available.
type Discovery interface {
	Repositories(context.Context, string, int) ([]Repo, error)
}

func repositories[T interface{ repo() Repo }](ctx context.Context, b *base, token, path string) ([]Repo, error) {
	var rows []T
	if err := b.get(ctx, token, b.api(path), &rows); err != nil {
		return nil, err
	}
	out := make([]Repo, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.repo())
	}
	return out, nil
}

func (g *github) Repositories(ctx context.Context, token string, n int) ([]Repo, error) {
	return repositories[ghRepo](ctx, &g.base, token, fmt.Sprintf("/user/repos?per_page=100&page=%d", n))
}

func (g *gitlab) Repositories(ctx context.Context, token string, n int) ([]Repo, error) {
	return repositories[glProject](ctx, &g.base, token, fmt.Sprintf("/projects?membership=true&per_page=100&page=%d", n))
}

func (g *forgejo) Repositories(ctx context.Context, token string, n int) ([]Repo, error) {
	return repositories[fjRepo](ctx, &g.base, token, fmt.Sprintf("/user/repos?limit=50&page=%d", n))
}
