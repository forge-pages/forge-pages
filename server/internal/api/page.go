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
// 13.2). c says how.
func page[T any](r *request, rows []T, c collection[T]) (apitypes.Page[T], error) {
	keys := make([]string, len(c.sort))
	for i, k := range c.sort {
		keys[i] = k.name
	}
	p, err := parsePage(r, keys, c.order)
	if err != nil {
		return apitypes.Page[T]{}, err
	}
	sortBy := c.sort[slices.Index(keys, p.sort)].value
	type entry struct {
		index      int
		value, tie string
	}
	entries := make([]entry, 0, len(rows))
	for i, row := range rows {
		if p.search != "" && !slices.ContainsFunc(c.search(row), func(s string) bool { return strings.Contains(store.Fold(s), p.search) }) {
			continue
		}
		entries = append(entries, entry{i, sortBy(row), c.tie(row)})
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

// collection says how in-memory paging sorts and searches rows. Sort values compare as strings, so
// numbers are zero-padded and times have a fixed width.
type collection[T any] struct {
	sort   []sortKey[T] // the first one is the default
	order  string       // the default order
	search func(T) []string
	tie    func(T) string // orders rows with equal sort values; unique per collection
}

type sortKey[T any] struct {
	name  string
	value func(T) string
}

func sortID(n int64) string { return strconv.FormatInt(n, 10) }

// sortNumber pads a non-negative number so it sorts as a string.
func sortNumber(n int64) string { return strings.Repeat("0", max(0, 20-len(sortID(n)))) + sortID(n) }

// sortTime has a fixed width so it sorts as a string, unlike RFC 3339 with trimmed fractions.
func sortTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000") }

var projectRows = collection[apitypes.Project]{
	sort: []sortKey[apitypes.Project]{
		{"name", func(p apitypes.Project) string { return p.Name }},
		{"created_at", func(p apitypes.Project) string { return sortTime(p.CreatedAt) }},
		{"updated_at", func(p apitypes.Project) string { return sortTime(p.UpdatedAt) }},
		{"repo", func(p apitypes.Project) string { return p.Repo }},
		{"forge", func(p apitypes.Project) string { return p.Forge }},
	},
	order:  "asc",
	search: func(p apitypes.Project) []string { return []string{p.Name, p.Repo, p.Forge, p.Namespace} },
	tie:    func(p apitypes.Project) string { return p.Name },
}

var deploymentRows = collection[apitypes.Deployment]{
	sort: []sortKey[apitypes.Deployment]{
		{"created_at", func(d apitypes.Deployment) string { return sortTime(d.CreatedAt) }},
		{"id", func(d apitypes.Deployment) string { return sortNumber(d.ID) }},
		{"status", func(d apitypes.Deployment) string { return d.Status }},
		{"environment", func(d apitypes.Deployment) string { return d.Environment }},
	},
	order: "desc",
	search: func(d apitypes.Deployment) []string {
		s := []string{sortID(d.ID), d.Status, d.Environment, d.CommitSHA, d.Ref, d.CreatedBy}
		if d.CI != nil {
			s = append(s, d.CI.Actor, d.CI.Workflow, d.CI.RunID, d.CI.RunNumber)
		}
		return s
	},
	tie: func(d apitypes.Deployment) string { return sortNumber(d.ID) },
}

var previewRows = collection[apitypes.Preview]{
	sort: []sortKey[apitypes.Preview]{
		{"number", func(p apitypes.Preview) string { return sortNumber(p.Number) }},
		{"updated_at", func(p apitypes.Preview) string { return sortTime(p.UpdatedAt) }},
		{"expires_at", func(p apitypes.Preview) string { return sortTime(p.ExpiresAt) }},
	},
	order:  "asc",
	search: func(p apitypes.Preview) []string { return []string{sortID(p.Number), p.URL} },
	tie:    func(p apitypes.Preview) string { return sortNumber(p.Number) },
}

var tokenRows = collection[apitypes.ProjectToken]{
	sort: []sortKey[apitypes.ProjectToken]{
		{"created_at", func(t apitypes.ProjectToken) string { return sortTime(t.CreatedAt) }},
		{"id", func(t apitypes.ProjectToken) string { return sortNumber(t.ID) }},
		{"description", func(t apitypes.ProjectToken) string { return t.Description }},
	},
	order:  "desc",
	search: func(t apitypes.ProjectToken) []string { return []string{sortID(t.ID), t.Description, t.Repo} },
	tie:    func(t apitypes.ProjectToken) string { return sortNumber(t.ID) },
}

var memberRows = collection[apitypes.NamespaceMember]{
	sort: []sortKey[apitypes.NamespaceMember]{
		{"identity", func(m apitypes.NamespaceMember) string { return m.Identity }},
		{"joined_at", func(m apitypes.NamespaceMember) string { return sortTime(m.JoinedAt) }},
	},
	order:  "asc",
	search: func(m apitypes.NamespaceMember) []string { return []string{m.Identity, m.AccountName, m.Status} },
	tie:    func(m apitypes.NamespaceMember) string { return m.Identity },
}

var certificateRows = collection[apitypes.TLSStatus]{
	sort: []sortKey[apitypes.TLSStatus]{
		{"attention", func(c apitypes.TLSStatus) string { return strconv.Itoa(apitypes.TLSAttention(c)) }},
		{"hostname", func(c apitypes.TLSStatus) string { return c.Hostname }},
		{"state", func(c apitypes.TLSStatus) string { return c.State }},
		{"kind", func(c apitypes.TLSStatus) string { return c.Kind }},
		{"project", func(c apitypes.TLSStatus) string { return c.Project }},
	},
	order:  "asc",
	search: func(c apitypes.TLSStatus) []string { return []string{c.Hostname, c.State, c.Kind, c.Project} },
	tie:    func(c apitypes.TLSStatus) string { return c.Hostname },
}

var sessionRows = collection[wire.Session]{
	sort: []sortKey[wire.Session]{
		{"created_at", func(s wire.Session) string { return sortTime(s.CreatedAt) }},
		{"last_used_at", func(s wire.Session) string { return sortTime(s.LastUsedAt) }},
		{"expires_at", func(s wire.Session) string { return sortTime(s.ExpiresAt) }},
	},
	order:  "desc",
	search: func(s wire.Session) []string { return []string{s.Client} },
	tie:    func(s wire.Session) string { return s.ID },
}

var impactRows = collection[wire.Impact]{
	sort: []sortKey[wire.Impact]{
		{"name", func(i wire.Impact) string { return i.Name }},
		{"kind", func(i wire.Impact) string { return string(i.Kind) }},
	},
	order:  "asc",
	search: func(i wire.Impact) []string { return []string{i.Name, string(i.Kind), string(i.Action)} },
	tie:    func(i wire.Impact) string { return string(i.Kind) + "\x00" + i.Name },
}

var repositoryRows = collection[wire.Repository]{
	sort: []sortKey[wire.Repository]{
		{"repo", func(r wire.Repository) string { return r.Repo }},
		{"forge", func(r wire.Repository) string { return r.Forge }},
	},
	order:  "asc",
	search: func(r wire.Repository) []string { return []string{r.Repo} },
	tie:    func(r wire.Repository) string { return r.Forge + "\x00" + r.RepoID },
}
