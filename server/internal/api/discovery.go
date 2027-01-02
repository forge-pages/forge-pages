package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/wire"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

const (
	// discoveryTTL is how long what a forge reported is reused.
	discoveryTTL = 20 * time.Second
	// discoveryTimeout bounds one crawl, which outlives the request that started it.
	discoveryTimeout = 2 * time.Minute
	// discoveryPages bounds the provider pages one crawl follows.
	discoveryPages = 500
)

// discoveryKey identifies what one credential of one identity sees. Filters, search, sort and
// paging are applied to the cached list, so they never cause another crawl.
type discoveryKey struct {
	account, identity int64
	host, credential  string
}

// canEnableKey caches whether an account may enable a namespace from the discovery list, with the identities
// (and forge logins) it has linked.
type canEnableKey struct {
	account                     int64
	identities, namespace, nsID string
}

// discovered is what one crawl found. Without ok, repositories are missing: the forge failed or the
// identity sees more than discoveryPages pages.
type discovered struct {
	rows []forge.Repo
	ok   bool
}

func (a *API) discoveryCaches() {
	a.discoveryOnce.Do(func() {
		a.discoveryCache = ttlcache.New[discoveryKey, discovered](discoveryTTL, a.Now)
		a.canEnableCache = ttlcache.New[canEnableKey, bool](discoveryTTL, a.Now)
	})
}

// discover lists the repositories an identity sees. At most one crawl per credential runs at a
// time; concurrent requests share its result. slots limits all forge calls of the request.
func (a *API) discover(r *request, i db.ForgeIdentity, slots slots) ([]forge.Repo, bool) {
	provider, ok := a.Forges[i.Forge].(forge.Discovery)
	if !ok {
		return nil, false
	}
	if slots.take(r.ctx()) != nil { // an expired token is refreshed
		return nil, false
	}
	cred, err := a.Auth.Creds.IdentityToken(r.ctx(), i)
	slots.release()
	if err != nil {
		return nil, false
	}
	a.discoveryCaches()
	key := discoveryKey{i.AccountID, i.ID, i.Forge, secretbox.Hash(cred.Token)}
	if d, found := a.discoveryCache.Get(key); found {
		return d.rows, d.ok
	}
	flight := fmt.Sprintf("%d/%d/%s/%s", key.account, key.identity, key.host, key.credential)
	v, _, _ := a.discoveryFlight.Do(flight, func() (any, error) {
		if d, found := a.discoveryCache.Get(key); found {
			return d, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx()), discoveryTimeout)
		defer cancel()
		rows, ok := crawl(ctx, limited{provider, slots}, cred.Token)
		d := discovered{rows, ok}
		// Incomplete results too: searching and paging must not crawl a failing or huge forge again.
		a.discoveryCache.Set(key, d)
		return d, nil
	})
	d := v.(discovered)
	return d.rows, d.ok
}

// slots are the forge calls that may run at once.
type slots chan struct{}

// take waits for a free slot. Unless it fails, release must follow.
func (s slots) take(ctx context.Context) error {
	select {
	case s <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s slots) release() { <-s }

// limited is a provider whose calls each take one of the slots.
type limited struct {
	forge.Discovery
	slots slots
}

func (l limited) Repositories(ctx context.Context, token string, page int) ([]forge.Repo, error) {
	if err := l.slots.take(ctx); err != nil {
		return nil, err
	}
	defer l.slots.release()
	return l.Discovery.Repositories(ctx, token, page)
}

// maxCrawlAhead is how many provider pages a crawl requests at a time.
const maxCrawlAhead = 8

// crawl follows numbered provider pages to exhaustion. Some installations cap the requested size, so only
// an empty page is the end. Until then it asks for as many pages at a time as it has seen, up to
// maxCrawlAhead: a long list takes few round trips, and a short one no needless requests.
func crawl(ctx context.Context, provider forge.Discovery, token string) ([]forge.Repo, bool) {
	var rows []forge.Repo
	seen := map[string]bool{}
	type page struct {
		rows []forge.Repo
		err  error
	}
	for done := 0; done < discoveryPages; {
		pages := make([]page, min(max(done, 1), maxCrawlAhead, discoveryPages-done))
		var wg sync.WaitGroup
		for i := range pages {
			wg.Go(func() { pages[i].rows, pages[i].err = provider.Repositories(ctx, token, done+i+1) })
		}
		wg.Wait()
		for _, p := range pages {
			if p.err != nil {
				return rows, false
			}
			if len(p.rows) == 0 {
				return rows, true
			}
			before := len(rows)
			for _, repo := range p.rows {
				if repo.ID != "" && repo.Path != "" && !seen[repo.ID] {
					rows = append(rows, repo)
					seen[repo.ID] = true
				}
			}
			if len(rows) == before {
				return rows, false
			}
		}
		done += len(pages)
	}
	return rows, false
}

// eligibility explains, for one request, why discovered repositories can or can't be registered.
// It remembers what it looked up, so each namespace is checked once.
type eligibility struct {
	a          *API
	r          *request
	account    *db.Account
	identities string // see canEnableKey
	allowed    map[string]bool
}

func (e *eligibility) explain(v *wire.Repository, repo forge.Repo) error {
	ctx := e.r.ctx()
	if repo.Permission < forge.Admin && e.account.Role != accounts.RoleAdmin {
		v.Reason = store.Ptr(wire.RegistrationBlockAdminRequired)
		return nil
	}
	_, err := e.a.Store.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: v.Forge, ForgeRepoID: v.RepoID})
	switch {
	case err == nil:
		v.Reason = store.Ptr(wire.RegistrationBlockAlreadyRegistered)
		return nil
	case !store.IsNotFound(err):
		return err
	}
	nsKey := v.Forge + "\x00" + repo.NamespaceID + "\x00" + repo.NamespacePath
	enabled, seen := e.allowed[nsKey]
	if !seen {
		if enabled, err = e.a.Namespaces.Allowed(ctx, v.Forge, repo.NamespaceID, repo.NamespacePath); err != nil {
			return err
		}
		e.allowed[nsKey] = enabled
	}
	if enabled {
		v.Eligible = true
		return nil
	}
	v.Reason = store.Ptr(wire.RegistrationBlockNamespaceDisabled)
	return nil
}

// canEnable fills in, for explained rows in a disabled namespace, whether the account may enable it.
// repos are the rows' repositories.
func (e *eligibility) canEnable(rows []wire.Repository, repos []forge.Repo) {
	answers := map[canEnableKey]bool{}
	keys := make([]canEnableKey, len(rows))
	var ask []int // indexes of rows, one per namespace
	for i, v := range rows {
		if v.Reason == nil || *v.Reason != wire.RegistrationBlockNamespaceDisabled {
			continue
		}
		k := canEnableKey{e.account.ID, e.identities, v.Namespace, repos[i].NamespaceID}
		keys[i] = k
		if _, seen := answers[k]; seen {
			continue
		}
		can, cached := e.a.canEnableCache.Get(k)
		answers[k] = can
		if !cached {
			ask = append(ask, i)
		}
	}
	asked := make([]bool, len(ask))
	creds.Concurrently(len(ask), func(n int) {
		v, repo := rows[ask[n]], repos[ask[n]]
		check, err := e.a.Auth.Creds.NamespaceAdmins(e.r.ctx(), e.account.ID, v.Forge, v.Namespace, func(ctx context.Context, f forge.Forge, token string) (forge.Namespace, error) {
			return f.Namespace(ctx, token, repo.NamespacePath)
		})
		asked[n] = err == nil && len(check.Admins) > 0 && check.Namespace.ID == repo.NamespaceID
		if err == nil {
			e.a.canEnableCache.Set(keys[ask[n]], asked[n])
		}
	})
	for n, i := range ask {
		answers[keys[i]] = asked[n]
	}
	for i := range rows {
		rows[i].CanEnable = answers[keys[i]] // false for the zero key of other rows
	}
}

// GET /api/v1/repositories: what the caller's identities see on their forges, with whether each
// repository can be registered. Search, filters and paging work on the cached provider lists; the
// eligibility of rows is worked out only for the returned page, unless eligible=true filters on it.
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
	var linked strings.Builder
	var asked []db.ForgeIdentity
	for _, i := range ids {
		fmt.Fprintf(&linked, "%d@%d ", i.ID, i.UpdatedAt) // a login updates it
		if q.Get("forge") == "" || q.Get("forge") == i.Forge {
			asked = append(asked, i)
		}
	}
	found := make([]discovered, len(asked))
	free := make(slots, creds.MaxLookups)
	var wg sync.WaitGroup
	for n, i := range asked {
		wg.Go(func() { found[n].rows, found[n].ok = a.discover(r, i, free) })
	}
	wg.Wait()
	for n, i := range asked {
		if !found[n].ok && !slices.Contains(failures, i.Forge) {
			failures = append(failures, i.Forge)
		}
		for _, repo := range found[n].rows {
			k := key{i.Forge, repo.ID}
			if old, found := repos[k]; !found || repo.Permission > old.Permission {
				repos[k] = repo
			}
		}
	}
	e := &eligibility{a: a, r: r, account: pr.Account, identities: linked.String(), allowed: map[string]bool{}}
	onlyEligible := q.Get("eligible") == "true"
	out := []wire.Repository{}
	for k, repo := range repos {
		links := a.Forges.Links(k.host)
		v := wire.Repository{
			Forge: k.host, Repo: k.host + "/" + repo.Path, RepoID: k.id, Namespace: k.host + "/" + repo.NamespacePath,
			ForgeURL: links.Repo(repo.Path), NamespaceURL: links.Owner(repo.NamespacePath),
		}
		if ns := q.Get("namespace"); !inNamespace(ns, v.Namespace) && !inNamespace(ns, repo.NamespacePath) {
			continue
		}
		if !strings.Contains(store.Fold(v.Repo), store.Fold(q.Get("q"))) {
			continue
		}
		if onlyEligible {
			if err := e.explain(&v, repo); err != nil {
				return nil, err
			}
			if !v.Eligible {
				continue
			}
		}
		out = append(out, v)
	}
	result, err := page(r, out, repositoryRows)
	if err != nil {
		return result, err
	}
	if !onlyEligible {
		shown := make([]forge.Repo, len(result.Items))
		for i := range result.Items {
			v := &result.Items[i]
			shown[i] = repos[key{v.Forge, v.RepoID}]
			if err := e.explain(v, shown[i]); err != nil {
				return nil, err
			}
		}
		e.canEnable(result.Items, shown)
	}
	result.Failures = failures
	return result, nil
}
