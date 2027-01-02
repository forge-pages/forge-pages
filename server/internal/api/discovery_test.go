package api

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/forge"
)

// pagedForge serves pages of two repositories each. Page fail, if any, is an error.
type pagedForge struct {
	pages, fail int
	calls       atomic.Int64
}

func (f *pagedForge) Repositories(_ context.Context, _ string, n int) ([]forge.Repo, error) {
	f.calls.Add(1)
	if n == f.fail {
		return nil, errors.New("down")
	}
	if n > f.pages {
		return nil, nil
	}
	first := 2*n - 1
	return []forge.Repo{{ID: strconv.Itoa(first), Path: "acme/a"}, {ID: strconv.Itoa(first + 1), Path: "acme/b"}}, nil
}

func TestCrawl(t *testing.T) {
	for _, c := range []struct {
		name        string
		pages, fail int
		rows        int
		ok          bool
		maxCalls    int64
	}{
		{"none", 0, 0, 0, true, 1},
		{"one page", 1, 0, 2, true, 2},
		{"several rounds", 21, 0, 42, true, 32},
		{"a page fails", 21, 7, 12, false, 8},
		{"a page after the end fails", 5, 7, 10, true, 8},
		{"more than the limit", discoveryPages + 50, 0, 2 * discoveryPages, false, discoveryPages},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &pagedForge{pages: c.pages, fail: c.fail}
			rows, ok := crawl(t.Context(), f, "")
			if len(rows) != c.rows || ok != c.ok || f.calls.Load() > c.maxCalls {
				t.Fatalf("%d rows, ok %v, %d calls; want %d, %v, at most %d", len(rows), ok, f.calls.Load(), c.rows, c.ok, c.maxCalls)
			}
			for i, r := range rows {
				if r.ID != strconv.Itoa(i+1) {
					t.Fatalf("row %d is repository %s", i, r.ID)
				}
			}
		})
	}
}
