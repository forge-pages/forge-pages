package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func listRequest(query string) *request {
	return &request{Request: httptest.NewRequest(http.MethodGet, "/api/v1/projects/docs/deployments?"+query, nil)}
}

func TestPageInMemory(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rows := []apitypes.Deployment{
		{ID: 1, CreatedAt: base, Status: "superseded", Environment: "production"},
		{ID: 2, CreatedAt: base.Add(100 * time.Millisecond), Status: "superseded", Environment: "production"},
		{ID: 3, CreatedAt: base, Status: "active", Environment: "preview", Ref: "refs/pull/10/head"},
		{ID: 10, CreatedAt: base.Add(time.Second), Status: "active", Environment: "production"},
	}
	ids := func(query string) ([]int64, int) {
		t.Helper()
		p, err := page(listRequest(query), rows, "created_at id status environment", "desc")
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		out := []int64{}
		for _, d := range p.Items {
			out = append(out, d.ID)
		}
		return out, p.Total
	}
	for _, c := range []struct {
		query string
		want  []int64
		total int
	}{
		// Newest first; equal times fall back to the ID; a whole second sorts after a fraction.
		{"", []int64{10, 2, 3, 1}, 4},
		{"order=asc", []int64{1, 3, 2, 10}, 4},
		{"sort=id&order=asc", []int64{1, 2, 3, 10}, 4},
		{"sort=status&order=asc", []int64{3, 10, 1, 2}, 4},
		{"page_size=2&page=2", []int64{3, 1}, 4},
		{"page_size=3&page=2", []int64{1}, 4},
		// Beyond the last page: no rows, but the real total.
		{"page_size=2&page=3", []int64{}, 4},
		// Search matches the text, not zero-padded sort values or timestamps.
		{"q=0", []int64{10, 3}, 2},
		{"q=2026", []int64{}, 0},
		{"q=PULL/10", []int64{3}, 1},
		{"q=Superseded&order=asc", []int64{1, 2}, 2},
	} {
		got, total := ids(c.query)
		if total != c.total || len(got) != len(c.want) {
			t.Errorf("%q: got %v (total %d), want %v (total %d)", c.query, got, total, c.want, c.total)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: got %v, want %v", c.query, got, c.want)
				break
			}
		}
	}
}

func TestPageRejectsInvalidParameters(t *testing.T) {
	for _, query := range []string{"page=0", "page=-1", "page=x", "page_size=0", "page_size=101", "page_size=", "sort=commit_sha", "order=up", "sort="} {
		_, err := page(listRequest(query), []apitypes.Deployment{}, "created_at id", "desc")
		if e, ok := apierr.As(err); !ok || e.Status != 400 || e.Code != "invalid_pagination" {
			t.Errorf("%q: got %v, want invalid_pagination", query, err)
		}
	}
	p, err := page(listRequest("page_size=100"), []apitypes.Deployment{}, "created_at id", "desc")
	if err != nil || p.PageSize != 100 || p.Page != 1 || p.Items == nil || p.Total != 0 {
		t.Fatalf("got %+v %v", p, err)
	}
	if p, err = page(listRequest(""), []apitypes.Deployment{}, "created_at id", "desc"); err != nil || p.PageSize != defaultPageSize {
		t.Fatalf("default page size: %+v %v", p, err)
	}
}
