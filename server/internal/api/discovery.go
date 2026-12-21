package api

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

type discoveryKey struct {
	account, identity         int64
	host, credential, filters string
}

func (a *API) discover(r *request, i db.ForgeIdentity) ([]forge.Repo, bool) {
	provider, ok := a.Forges[i.Forge].(forge.Discovery)
	if !ok {
		return nil, false
	}
	cred, err := a.Auth.Creds.IdentityToken(r.ctx(), i)
	if err != nil {
		return nil, false
	}
	q := r.URL.Query()
	q.Del("page")
	q.Del("page_size")
	key := discoveryKey{i.AccountID, i.ID, i.Forge, secretbox.Hash(cred.Token), q.Encode()}
	a.discoveryOnce.Do(func() { a.discoveryCache = ttlcache.New[discoveryKey, []forge.Repo](20*time.Second, a.Now) })
	if rows, found := a.discoveryCache.Get(key); found {
		return rows, true
	}
	var rows []forge.Repo
	// Follow numbered provider pages to exhaustion. Some installations cap the requested size.
	seen := map[string]bool{}
	for n := 1; n <= 500; n++ {
		batch, err := provider.Repositories(r.ctx(), cred.Token, n)
		if err != nil {
			return rows, false
		}
		if len(batch) == 0 {
			a.discoveryCache.Set(key, rows)
			return rows, true
		}
		before := len(rows)
		for _, repo := range batch {
			if repo.ID != "" && repo.Path != "" && !seen[repo.ID] {
				rows = append(rows, repo)
				seen[repo.ID] = true
			}
		}
		if len(rows) == before {
			return rows, false
		}
	}
	return rows, false
}

func (a *API) listRepositories(r *request) (any, error) {
	pr, err := r.human()
	if err != nil {
		return nil, err
	}
	ids, err := a.Store.ListAccountIdentities(r.ctx(), pr.Account.ID)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	failures := []string{}
	type key struct{ host, id string }
	repos := map[key]forge.Repo{}
	for _, i := range ids {
		if q.Get("forge") != "" && q.Get("forge") != i.Forge {
			continue
		}
		rows, ok := a.discover(r, i)
		if !ok && !slices.Contains(failures, i.Forge) {
			failures = append(failures, i.Forge)
		}
		for _, repo := range rows {
			k := key{i.Forge, repo.ID}
			if old, found := repos[k]; !found || repo.Permission > old.Permission {
				repos[k] = repo
			}
		}
	}
	out := []wire.Repository{}
	canEnable := map[string]bool{}
	for k, repo := range repos {
		v := wire.Repository{Forge: k.host, Repo: k.host + "/" + repo.Path, RepoId: k.id, Namespace: k.host + "/" + repo.NamespacePath}
		if ns := q.Get("namespace"); ns != "" && ns != v.Namespace && ns != repo.NamespacePath {
			continue
		}
		if !strings.Contains(strings.ToLower(v.Repo), strings.ToLower(q.Get("q"))) {
			continue
		}
		if repo.Permission < forge.Admin && pr.Account.Role != accounts.RoleAdmin {
			v.Reason = store.Ptr("admin_required")
		} else {
			_, err = a.Store.GetProjectByRepo(r.ctx(), db.GetProjectByRepoParams{Forge: k.host, ForgeRepoID: k.id})
			switch {
			case err == nil:
				v.Reason = store.Ptr("already_registered")
			case !store.IsNotFound(err):
				return nil, err
			default:
				enabled, err := a.Namespaces.Allowed(r.ctx(), k.host, repo.NamespaceID, repo.NamespacePath)
				if err != nil {
					return nil, err
				}
				if enabled {
					v.Eligible = true
				} else {
					v.Reason = store.Ptr("namespace_disabled")
					if _, seen := canEnable[v.Namespace]; !seen {
						check, err := a.Auth.Creds.NamespaceAdmins(r.ctx(), pr.Account.ID, k.host, v.Namespace, func(ctx context.Context, f forge.Forge, token string) (forge.Namespace, error) {
							return f.Namespace(ctx, token, repo.NamespacePath)
						})
						canEnable[v.Namespace] = err == nil && len(check.Admins) > 0 && check.Namespace.ID == repo.NamespaceID
					}
					v.CanEnable = canEnable[v.Namespace]
				}
			}
		}
		if v.Eligible || q.Get("eligible") != "true" {
			out = append(out, v)
		}
	}
	result, err := page(r, out, "repo forge", "asc")
	result.Failures = failures
	return result, err
}
