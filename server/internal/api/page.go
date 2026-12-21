package api

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

func page[T any](r *request, rows []T, fields, order string) (apitypes.Page[T], error) {
	var result apitypes.Page[T]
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
	p, size := number("page", 1), number("page_size", 25)
	keys := strings.Fields(fields)
	sort := keys[0]
	if q.Has("sort") {
		sort = q.Get("sort")
	}
	if q.Has("order") {
		order = q.Get("order")
	}
	if p < 1 || size < 1 || size > 100 || !slices.Contains(keys, sort) || (order != "desc" && order != "asc") {
		return result, apierr.BadRequest("invalid_pagination", "invalid page, page_size, sort or order")
	}
	type entry struct {
		index      int
		value, tie string
	}
	entries := make([]entry, 0, len(rows))
	search := strings.ToLower(q.Get("q"))
	for i, row := range rows {
		values, tie := pageFields(row)
		if search != "" && !strings.Contains(strings.ToLower(strings.Join(values, " ")), search) {
			continue
		}
		entries = append(entries, entry{i, values[slices.Index(keys, sort)], tie})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		n := cmp.Or(cmp.Compare(a.value, b.value), cmp.Compare(a.tie, b.tie))
		if order == "desc" {
			return -n
		}
		return n
	})
	result = apitypes.Page[T]{Page: p, PageSize: size, Total: len(entries), Items: []T{}}
	start := min(int64(len(entries)), int64(p-1)*int64(size))
	for _, e := range entries[start:min(int64(len(entries)), start+int64(size))] {
		result.Items = append(result.Items, rows[e.index])
	}
	return result, nil
}

func pageFields(row any) ([]string, string) {
	id := func(n int64) string { return fmt.Sprintf("%020d", n) }
	date := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	switch x := row.(type) {
	case apitypes.Project:
		return []string{x.Name, date(x.CreatedAt), date(x.UpdatedAt), x.Repo, x.Forge, x.Namespace}, x.Name
	case apitypes.Deployment:
		return []string{date(x.CreatedAt), id(x.ID), x.Status, x.Environment, x.CommitSHA, x.Ref, x.CreatedBy}, id(x.ID)
	case apitypes.Preview:
		return []string{id(x.Number), date(x.UpdatedAt), date(x.ExpiresAt), x.URL}, id(x.Number)
	case apitypes.ProjectToken:
		return []string{date(x.CreatedAt), id(x.ID), x.Description, x.Repo}, id(x.ID)
	case apitypes.Namespace:
		return []string{x.Namespace, date(x.EnabledAt)}, x.Namespace
	case apitypes.NamespaceMember:
		return []string{x.Identity, date(x.JoinedAt), x.AccountName}, x.Identity
	case apitypes.User:
		return []string{x.Name, date(x.CreatedAt), id(x.ID)}, id(x.ID)
	case apitypes.Invite:
		return []string{date(x.CreatedAt), id(x.ID), date(x.ExpiresAt), x.Status, x.CreatedByName}, id(x.ID)
	case apitypes.TLSStatus:
		return []string{x.Hostname, x.State}, x.Hostname
	case wire.Session:
		return []string{date(x.CreatedAt), date(x.LastUsedAt), date(x.ExpiresAt), x.Client}, x.Id
	case wire.Impact:
		return []string{x.Name, x.Kind, x.Action}, x.Kind + x.Name
	case wire.Repository:
		return []string{x.Repo, x.Forge}, x.Forge + "/" + x.RepoId
	}
	panic("missing pagination fields")
}
