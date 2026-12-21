package api

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/store"
)

// Page size bounds of every collection (ADR-0016).
const (
	defaultPageSize = 25
	maxPageSize     = 100
)

// pageQuery is a validated list request: page, page_size, sort, order and q.
type pageQuery struct {
	page, size  int
	sort, order string
	search      string // lower case; "" matches every row
}

func (p pageQuery) desc() bool    { return p.order == "desc" }
func (p pageQuery) offset() int64 { return int64(p.page-1) * int64(p.size) }
func (p pageQuery) limit() int64  { return int64(p.size) }
func (p pageQuery) descInt() int64 {
	if p.desc() {
		return 1
	}
	return 0
}

// parsePage validates the list parameters against an endpoint's sort keys. The first key and order
// are the defaults.
func parsePage(r *request, keys []string, order string) (pageQuery, error) {
	q := r.URL.Query()
	number := func(name string, fallback int) int {
		if !q.Has(name) {
			return fallback
		}
		n, err := strconv.ParseUint(q.Get(name), 10, 31)
		if err != nil {
			return 0
		}
		return int(n)
	}
	p := pageQuery{page: number("page", 1), size: number("page_size", defaultPageSize), sort: keys[0], order: order, search: store.Fold(q.Get("q"))}
	if q.Has("sort") {
		p.sort = q.Get("sort")
	}
	if q.Has("order") {
		p.order = q.Get("order")
	}
	if p.page < 1 || p.size < 1 || p.size > maxPageSize || !slices.Contains(keys, p.sort) || (p.order != "desc" && p.order != "asc") {
		return p, apierr.BadRequest("invalid_pagination", "invalid page, page_size, sort or order")
	}
	return p, nil
}

// sqlPage wraps a page of rows that the store already filtered, sorted and sliced.
func sqlPage[T any](p pageQuery, items []T, total int64) apitypes.Page[T] {
	if items == nil {
		items = []T{}
	}
	return apitypes.Page[T]{Page: p.page, PageSize: p.size, Total: int(total), Items: items}
}

// page filters, sorts and slices rows the caller is allowed to see, in memory. Use it where
// visibility depends on live forge permissions or the rows don't come from the database (spec
// 13.2). fields lists the allowed sort keys, the first one being the default.
func page[T any](r *request, rows []T, fields, order string) (apitypes.Page[T], error) {
	p, err := parsePage(r, strings.Fields(fields), order)
	if err != nil {
		return apitypes.Page[T]{}, err
	}
	type entry struct {
		index      int
		value, tie string
	}
	entries := make([]entry, 0, len(rows))
	for i, row := range rows {
		f := pageFields(row)
		if p.search != "" && !slices.ContainsFunc(f.search, func(s string) bool { return strings.Contains(store.Fold(s), p.search) }) {
			continue
		}
		value, ok := f.sort[p.sort]
		if !ok {
			panic("missing pagination sort key " + p.sort)
		}
		entries = append(entries, entry{i, value, f.tie})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		n := cmp.Or(cmp.Compare(a.value, b.value), cmp.Compare(a.tie, b.tie))
		if p.desc() {
			return -n
		}
		return n
	})
	result := apitypes.Page[T]{Page: p.page, PageSize: p.size, Total: len(entries), Items: []T{}}
	start := min(int64(len(entries)), p.offset())
	for _, e := range entries[start:min(int64(len(entries)), start+p.limit())] {
		result.Items = append(result.Items, rows[e.index])
	}
	return result, nil
}

// rowFields are what in-memory paging sorts and searches a row by. Sort values compare as
// strings, so numbers are zero-padded and times have a fixed width. tie is unique per collection.
type rowFields struct {
	sort   map[string]string
	search []string
	tie    string
}

func sortID(n int64) string { return strconv.FormatInt(n, 10) }

// sortNumber pads a non-negative number so it sorts as a string.
func sortNumber(n int64) string { return strings.Repeat("0", max(0, 20-len(sortID(n)))) + sortID(n) }

// sortTime has a fixed width so it sorts as a string, unlike RFC 3339 with trimmed fractions.
func sortTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000") }

func pageFields(row any) rowFields {
	switch x := row.(type) {
	case apitypes.Project:
		return rowFields{
			sort:   map[string]string{"name": x.Name, "created_at": sortTime(x.CreatedAt), "updated_at": sortTime(x.UpdatedAt), "repo": x.Repo, "forge": x.Forge},
			search: []string{x.Name, x.Repo, x.Forge, x.Namespace}, tie: x.Name,
		}
	case apitypes.Deployment:
		return rowFields{
			sort:   map[string]string{"created_at": sortTime(x.CreatedAt), "id": sortNumber(x.ID), "status": x.Status, "environment": x.Environment},
			search: []string{sortID(x.ID), x.Status, x.Environment, x.CommitSHA, x.Ref, x.CreatedBy}, tie: sortNumber(x.ID),
		}
	case apitypes.Preview:
		return rowFields{
			sort:   map[string]string{"number": sortNumber(x.Number), "updated_at": sortTime(x.UpdatedAt), "expires_at": sortTime(x.ExpiresAt)},
			search: []string{sortID(x.Number), x.URL}, tie: sortNumber(x.Number),
		}
	case apitypes.ProjectToken:
		return rowFields{
			sort:   map[string]string{"created_at": sortTime(x.CreatedAt), "id": sortNumber(x.ID), "description": x.Description},
			search: []string{sortID(x.ID), x.Description, x.Repo}, tie: sortNumber(x.ID),
		}
	case apitypes.NamespaceMember:
		return rowFields{
			sort:   map[string]string{"identity": x.Identity, "joined_at": sortTime(x.JoinedAt)},
			search: []string{x.Identity, x.AccountName, x.Status}, tie: x.Identity,
		}
	case apitypes.TLSStatus:
		return rowFields{
			sort:   map[string]string{"attention": strconv.Itoa(apitypes.TLSAttention(x)), "hostname": x.Hostname, "state": x.State, "kind": x.Kind, "project": x.Project},
			search: []string{x.Hostname, x.State, x.Kind, x.Project}, tie: x.Hostname,
		}
	case wire.Session:
		return rowFields{
			sort:   map[string]string{"created_at": sortTime(x.CreatedAt), "last_used_at": sortTime(x.LastUsedAt), "expires_at": sortTime(x.ExpiresAt)},
			search: []string{x.Client}, tie: x.Id,
		}
	case wire.Impact:
		return rowFields{
			sort:   map[string]string{"name": x.Name, "kind": x.Kind},
			search: []string{x.Name, x.Kind, x.Action}, tie: x.Kind + "\x00" + x.Name,
		}
	case wire.Repository:
		return rowFields{
			sort:   map[string]string{"repo": x.Repo, "forge": x.Forge},
			search: []string{x.Repo}, tie: x.Forge + "\x00" + x.RepoId,
		}
	}
	panic("missing pagination fields")
}
