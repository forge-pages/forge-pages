// Package namespaces manages enabled namespaces and their members: personal auto-enable, org/group
// enable (or join) with a live owner/admin check, leave, disable, the deploy-time check, and the daily
// GitLab path refresh (spec 2.3, 8.2, ADR-0009).
package namespaces

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/creds"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
	"github.com/forge-pages/forge-pages/server/internal/ttlcache"
)

// ProjectDeleter deletes a project and its files (implemented by the deploy service).
type ProjectDeleter interface {
	DeleteProject(ctx context.Context, p db.Project) error
}

// Service manages namespaces.
type Service struct {
	*Allowlist
	Creds    *creds.Service
	Projects ProjectDeleter
	Log      *slog.Logger
	Now      func() time.Time

	statuses  *ttlcache.Cache[memberKey, string]
	disablers *ttlcache.Cache[disableKey, bool]
	repos     *ttlcache.Cache[repoKey, creds.RepoLookup]
}

// repoKey caches where an account's identities found a repository.
type repoKey struct {
	account     int64
	forge, repo string
}

// disableKey caches whether an account may disable a namespace.
type disableKey struct{ namespace, account int64 }

// New returns the namespace service.
func New(a *Allowlist, c *creds.Service, projects ProjectDeleter, log *slog.Logger, now func() time.Time) *Service {
	return &Service{
		Allowlist: a, Creds: c, Projects: projects, Log: log, Now: now,
		statuses: ttlcache.New[memberKey, string](memberTTL, now), disablers: ttlcache.New[disableKey, bool](memberTTL, now),
		repos: ttlcache.New[repoKey, creds.RepoLookup](memberTTL, now),
	}
}

// ParseRef splits "github.com/acme" or "gitlab.com/acme/web" into forge host and path.
func ParseRef(ref string) (host, path string, err error) {
	host, path, ok := strings.Cut(strings.Trim(ref, "/"), "/")
	if !ok || host == "" || path == "" {
		return "", "", apierr.BadRequest("invalid_namespace", "namespace must look like <forge host>/<path>, e.g. github.com/acme")
	}
	return strings.ToLower(host), path, nil
}

// EnablePersonal enables the user's own namespace after a login, with that identity as its member.
func (s *Service) EnablePersonal(ctx context.Context, f forge.Forge, token string, u forge.User, identityID, accountID int64) error {
	ns, err := f.PersonalNamespace(ctx, token, u)
	if err != nil {
		return err
	}
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		row, err := q.UpsertNamespace(ctx, db.UpsertNamespaceParams{
			Forge: f.Host(), ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: forge.KindUser, EnabledBy: &accountID, EnabledAt: s.Now().Unix(),
		})
		if err != nil {
			return err
		}
		_, err = q.AddNamespaceMember(ctx, db.AddNamespaceMemberParams{NamespaceID: row.ID, IdentityID: identityID, JoinedAt: s.Now().Unix()})
		return err
	})
}

// Results of Enable.
const (
	Enabled       = apitypes.NamespaceEnabled       // the namespace is new on this server
	Joined        = apitypes.NamespaceJoined        // it was enabled already; the caller's identities joined it
	AlreadyMember = apitypes.NamespaceAlreadyMember // nothing changed
)

// EnableResult is what Enable did.
type EnableResult struct {
	Namespace db.Namespace
	Result    string
}

// Enable enables an org/group (or the caller's own user namespace) after a live forge check, or
// joins it when it's enabled already. Every one of the caller's identities on the forge that is an
// owner/admin of it becomes a member (ADR-0009), or only identity (<host>/<username>) when given.
func (s *Service) Enable(ctx context.Context, acc db.Account, ref, identity string) (EnableResult, error) {
	host, path, err := ParseRef(ref)
	if err != nil {
		return EnableResult{}, err
	}
	check, err := s.Creds.NamespaceAdmins(ctx, acc.ID, host, host+"/"+path, func(ctx context.Context, f forge.Forge, token string) (forge.Namespace, error) {
		return f.Namespace(ctx, token, path)
	})
	if err != nil {
		return EnableResult{}, err
	}
	ns, admins := check.Namespace, check.Admins
	if len(admins) == 0 && check.Unusable != nil {
		return EnableResult{}, check.Unusable // an identity we couldn't use might be the admin
	}
	if !check.Found {
		return EnableResult{}, apierr.NotFound("namespace_not_found", "%s/%s doesn't exist (or you can't see it)", host, path)
	}
	if len(admins) == 0 {
		return EnableResult{}, apierr.Forbidden("not_namespace_admin", "you must be an owner/admin of %s/%s on %s to enable it", host, ns.Path, host).
			WithHint("%s", adminHint(s.Forges[host].Type()))
	}
	if identity != "" {
		ids, err := s.Store.ListAccountIdentities(ctx, acc.ID)
		if err != nil {
			return EnableResult{}, err
		}
		var selected []int64
		for _, i := range ids {
			if strings.EqualFold(i.Forge+"/"+i.Username, identity) && slices.Contains(admins, i.ID) {
				selected = append(selected, i.ID)
			}
		}
		if len(selected) != 1 {
			return EnableResult{}, apierr.Forbidden("not_namespace_admin", "select one linked owner of %s", ref)
		}
		admins = selected
	}
	var res EnableResult
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		_, err := q.GetNamespace(ctx, db.GetNamespaceParams{Forge: host, ForgeNamespaceID: ns.ID})
		created := store.IsNotFound(err)
		if err != nil && !created {
			return err
		}
		// On conflict the upsert keeps enabled_by: it records the first enabler only.
		if res.Namespace, err = q.UpsertNamespace(ctx, db.UpsertNamespaceParams{
			Forge: host, ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: ns.Kind, EnabledBy: &acc.ID, EnabledAt: s.Now().Unix(),
		}); err != nil {
			return err
		}
		var added int64
		for _, id := range admins {
			n, err := q.AddNamespaceMember(ctx, db.AddNamespaceMemberParams{NamespaceID: res.Namespace.ID, IdentityID: id, JoinedAt: s.Now().Unix()})
			if err != nil {
				return err
			}
			added += n
		}
		switch {
		case created:
			res.Result = Enabled
		case added > 0:
			res.Result = Joined
		default:
			res.Result = AlreadyMember
		}
		return nil
	})
	return res, err
}

// Enabled returns an enabled namespace by "<host>/<path>", or 404 namespace_not_found.
func (s *Service) Enabled(ctx context.Context, ref string) (db.Namespace, error) {
	return s.enabled(ctx, ref)
}

// enabled returns an enabled namespace by "<host>/<path>".
func (s *Service) enabled(ctx context.Context, ref string) (db.Namespace, error) {
	host, path, err := ParseRef(ref)
	if err != nil {
		return db.Namespace{}, err
	}
	ns, err := s.Store.GetNamespaceByPath(ctx, db.GetNamespaceByPathParams{Forge: host, Path: path})
	if store.IsNotFound(err) {
		return db.Namespace{}, apierr.NotFound("namespace_not_found", "%s/%s is not enabled", host, path).
			WithHint("List namespaces with: git pages namespace list")
	}
	return ns, err
}

// MembershipChange is the state of a namespace after members left or were removed.
type MembershipChange struct {
	Namespace db.Namespace
	Members   int  // members left
	Disabled  bool // a personal namespace lost its member and was disabled
}

// Leave ends the memberships of all the account's identities in an org/group. The last member may
// leave: the namespace is then orphaned (it keeps deploying, and lists warn about it).
func (s *Service) Leave(ctx context.Context, acc db.Account, ref string) (MembershipChange, error) {
	ns, err := s.enabled(ctx, ref)
	if err != nil {
		return MembershipChange{}, err
	}
	if ns.Kind == forge.KindUser {
		return MembershipChange{}, apierr.Conflict("personal_namespace", "%s/%s is a personal namespace; it can't be left", ns.Forge, ns.Path).
			WithHint("Disable it with: git pages namespace disable %s/%s (or unlink the identity)", ns.Forge, ns.Path)
	}
	res := MembershipChange{Namespace: ns}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteAccountNamespaceMembers(ctx, db.DeleteAccountNamespaceMembersParams{NamespaceID: ns.ID, AccountID: acc.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return apierr.Conflict("not_member", "you aren't a member of %s/%s", ns.Forge, ns.Path)
		}
		left, err := q.ListNamespaceMemberIdentities(ctx, ns.ID)
		res.Members = len(left)
		return err
	})
	if err == nil {
		s.Log.Info("left namespace", "namespace", ns.Forge+"/"+ns.Path, "account", acc.ID, "members_left", res.Members)
	}
	return res, err
}

// MayRemoveMember tells whether acc may remove other identities from a namespace (RemoveMember):
// server admins only, whatever the namespace. Members end their own memberships with Leave.
func MayRemoveMember(acc db.Account) bool { return acc.Role == accounts.RoleAdmin }

// RemoveMember removes one member identity ("<host>/<username>") from a namespace. Admins only.
// A personal namespace that loses its member is disabled; an org may be orphaned.
func (s *Service) RemoveMember(ctx context.Context, acc db.Account, ref, identity string) (MembershipChange, error) {
	if !MayRemoveMember(acc) {
		return MembershipChange{}, apierr.Forbidden("forbidden", "only server admins can remove namespace members").
			WithHint("To end your own memberships, run: git pages namespace leave %s", ref)
	}
	ns, err := s.enabled(ctx, ref)
	if err != nil {
		return MembershipChange{}, err
	}
	host, username, ok := strings.Cut(strings.Trim(identity, "/"), "/")
	if !ok || username == "" {
		return MembershipChange{}, apierr.BadRequest("invalid_identity", "the member must look like <forge host>/<username>, e.g. github.com/alice")
	}
	res := MembershipChange{Namespace: ns}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		members, err := q.ListNamespaceMemberIdentities(ctx, ns.ID)
		if err != nil {
			return err
		}
		var names []string
		for _, m := range members {
			names = append(names, m.Forge+"/"+m.Username)
			if !strings.EqualFold(m.Forge, host) || !strings.EqualFold(m.Username, username) {
				continue
			}
			if _, err := q.DeleteNamespaceMember(ctx, db.DeleteNamespaceMemberParams{NamespaceID: ns.ID, IdentityID: m.ID}); err != nil {
				return err
			}
			res.Members = len(members) - 1
			n, err := q.DeleteMemberlessPersonalNamespaces(ctx)
			res.Disabled = n > 0 && ns.Kind == forge.KindUser
			return err
		}
		e := apierr.NotFound("member_not_found", "%s is not a member of %s/%s", identity, ns.Forge, ns.Path)
		if len(names) > 0 {
			return e.WithHint("Members: %s", strings.Join(names, ", "))
		}
		return e.WithHint("%s/%s has no members.", ns.Forge, ns.Path)
	})
	if err == nil {
		s.Log.Info("namespace member removed", "namespace", ns.Forge+"/"+ns.Path, "member", identity, "by", acc.ID, "disabled", res.Disabled)
	}
	return res, err
}

// Member statuses: does the identity still verify as an owner/admin of the namespace on the forge?
const (
	MemberOwner      = apitypes.MemberOwner
	MemberNotOwner   = apitypes.MemberNotOwner
	MemberUnverified = apitypes.MemberUnverified // no usable token, or the forge couldn't be asked
)

// memberTTL is how long a member's verified status is cached.
const memberTTL = 60 * time.Second

// Member is a namespace member with its live status.
type Member struct {
	IdentityID  int64
	Forge       string
	Username    string
	AccountID   int64
	AccountName string
	JoinedAt    int64
	Status      string
}

type memberKey struct{ namespace, identity int64 }

// MembersOf returns one namespace's members, each checked live on the forge.
func (s *Service) MembersOf(ctx context.Context, ns db.Namespace) ([]Member, error) {
	rows, err := s.Store.ListNamespaceMembersOf(ctx, ns.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Member, len(rows))
	var g errgroup.Group // every member is asked about with its own token
	g.SetLimit(creds.MaxLookups)
	for i, r := range rows {
		g.Go(func() error {
			out[i] = s.member(ctx, ns, r)
			return nil
		})
	}
	return out, g.Wait()
}

func (s *Service) member(ctx context.Context, ns db.Namespace, r db.ListNamespaceMembersOfRow) Member {
	return Member{
		IdentityID: r.IdentityID, Forge: r.Forge, Username: r.Username, AccountID: r.AccountID,
		AccountName: r.AccountName, JoinedAt: r.JoinedAt, Status: s.memberStatus(ctx, ns, r.IdentityID),
	}
}

// memberStatus checks, live and cached, whether a member identity still owns/administers the namespace.
func (s *Service) memberStatus(ctx context.Context, ns db.Namespace, identityID int64) string {
	k := memberKey{ns.ID, identityID}
	if status, ok := s.statuses.Get(k); ok {
		return status
	}
	f, ok := s.Forges[ns.Forge]
	if !ok {
		return MemberUnverified
	}
	ident, err := s.Store.GetIdentityByID(ctx, identityID)
	if err != nil {
		return MemberUnverified
	}
	c, err := s.Creds.IdentityToken(ctx, ident)
	if err != nil {
		return MemberUnverified
	}
	isAdmin, err := f.IsNamespaceAdmin(ctx, c.Token, c.User, forge.Namespace{ID: ns.ForgeNamespaceID, Path: ns.Path, Kind: ns.Kind})
	switch {
	case errors.Is(err, forge.ErrNotFound):
		isAdmin = false // it can't even see the namespace any more
	case err != nil:
		return MemberUnverified
	}
	status := MemberNotOwner
	if isAdmin {
		status = MemberOwner
	}
	s.statuses.Set(k, status)
	return status
}

func adminHint(forgeType string) string {
	switch forgeType {
	case config.ForgeGitLab:
		return "GitLab groups need the Owner or Maintainer role."
	case config.ForgeGitHub:
		return "GitHub organizations need the owner role."
	default:
		return "Forgejo/Gitea organizations need you to be in the Owners team."
	}
}

// Disable disables a namespace. Allowed for server admins and current forge owners/admins.
func (s *Service) Disable(ctx context.Context, acc db.Account, ref string, deleteProjects bool) (int, error) {
	ns, err := s.AuthorizeDisable(ctx, acc, ref)
	if err != nil {
		return 0, err
	}
	deleted := 0
	if deleteProjects {
		projects, err := s.projectsNow(ctx, acc, ns, true)
		if err != nil {
			return 0, err
		}
		for _, p := range projects {
			if err := s.Projects.DeleteProject(ctx, p); err != nil {
				return deleted, err
			}
			deleted++
		}
	}
	return deleted, s.Store.DeleteNamespace(ctx, ns.ID)
}

// Affected previews which projects Disable deletes with deleteProjects.
func (s *Service) Affected(ctx context.Context, acc db.Account, ns db.Namespace) ([]db.Project, error) {
	return s.projectsNow(ctx, acc, ns, false)
}

// projectsNow lists the projects whose repository is in a namespace that acc may disable. ProjectsIn goes
// by what the last deploy or lookup stored, and a repository may have moved away since. Owners see every
// repository of their namespace, so one they can't find isn't in it. A server admin may not see them all;
// what is stored counts where the forge doesn't answer them. fresh skips lookups made within memberTTL.
func (s *Service) projectsNow(ctx context.Context, acc db.Account, ns db.Namespace, fresh bool) ([]db.Project, error) {
	stored, err := s.ProjectsIn(ctx, ns)
	if err != nil {
		return nil, err
	}
	// Refreshes an expired token once. The lookups below would each do it, and a refresh token works once.
	if len(stored) > 0 {
		_, _ = s.Creds.ForgeTokens(ctx, acc.ID, ns.Forge)
	}
	in := make([]bool, len(stored))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(creds.MaxLookups)
	for i, p := range stored {
		g.Go(func() error {
			look, err := s.findRepo(ctx, acc.ID, p, fresh)
			switch {
			case err == nil && look.Found:
				in[i] = s.covers(ns, look.Repo.NamespaceID, look.Repo.NamespacePath)
			case acc.Role == accounts.RoleAdmin:
				in[i] = true
			default:
				return err
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var out []db.Project
	for i, p := range stored {
		if in[i] {
			out = append(out, p)
		}
	}
	return out, nil
}

// findRepo looks a project's repository up with an account's identities. An identity that can't be asked
// is only an error when no other one finds it.
func (s *Service) findRepo(ctx context.Context, account int64, p db.Project, fresh bool) (creds.RepoLookup, error) {
	k := repoKey{account, p.Forge, p.ForgeRepoID}
	if look, ok := s.repos.Get(k); ok && !fresh {
		return look, nil
	}
	look, err := s.Creds.BestRepo(ctx, account, p.Forge, func(ctx context.Context, f forge.Forge, token string) (forge.Repo, error) {
		return f.RepoByID(ctx, token, p.ForgeRepoID)
	})
	if err != nil {
		return look, err
	}
	if !look.Found && look.Err != nil {
		return look, look.Err
	}
	s.repos.Set(k, look)
	return look, nil
}

// Allowlist answers whether a repository's namespace is enabled.
type Allowlist struct {
	Store  *store.Store
	Forges forge.Registry
}

// ProjectsIn lists the projects stored as belonging to a namespace (including GitLab subgroups).
func (s *Allowlist) ProjectsIn(ctx context.Context, ns db.Namespace) ([]db.Project, error) {
	all, err := s.Store.ListForgeProjects(ctx, ns.Forge)
	if err != nil {
		return nil, err
	}
	var out []db.Project
	for _, p := range all {
		if s.covers(ns, p.NamespaceID, p.NamespacePath) {
			out = append(out, p)
		}
	}
	return out, nil
}

// covers reports whether a repository in the namespace nsID at nsPath belongs to ns.
func (s *Allowlist) covers(ns db.Namespace, nsID, nsPath string) bool {
	if s.isGitLab(ns.Forge) {
		return oidc.MatchesGitLabNamespace(nsPath, ns.Path)
	}
	return nsID == ns.ForgeNamespaceID
}

func (s *Allowlist) isGitLab(host string) bool {
	f, ok := s.Forges[host]
	return ok && f.Type() == config.ForgeGitLab
}

// Allowed reports whether a repository's namespace is enabled (spec 3.3 rule 1). Namespaces are
// matched by immutable ID, except on GitLab where an enabled group also covers its subgroups by path.
func (s *Allowlist) Allowed(ctx context.Context, forgeHost, nsID, nsPath string) (bool, error) {
	if s.isGitLab(forgeHost) {
		nss, err := s.Store.ListForgeNamespaces(ctx, forgeHost)
		if err != nil {
			return false, err
		}
		for _, ns := range nss {
			if ns.ForgeNamespaceID == nsID {
				return true, nil
			}
			// A path may be reassigned to another group. Use path-based ancestry only
			// while we can verify the registered group's path by its immutable ID.
			if ns.CheckedAt != nil && (nsID == "" || !strings.EqualFold(nsPath, ns.Path)) &&
				oidc.MatchesGitLabNamespace(nsPath, ns.Path) {
				return true, nil
			}
		}
		return false, nil
	}
	_, err := s.Store.GetNamespace(ctx, db.GetNamespaceParams{Forge: forgeHost, ForgeNamespaceID: nsID})
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// namespaceByID reads a namespace by ID with its members' tokens, or anonymously when none of them
// can see it (e.g. an orphaned namespace).
func (s *Service) namespaceByID(ctx context.Context, f forge.Forge, ns db.Namespace) (forge.Namespace, error) {
	var tokens []string
	if members, err := s.Store.ListNamespaceMemberIdentities(ctx, ns.ID); err == nil {
		for _, m := range members {
			if c, err := s.Creds.IdentityToken(ctx, m); err == nil {
				tokens = append(tokens, c.Token)
			}
		}
	}
	tokens = append(tokens, "")
	var cur forge.Namespace
	var err error
	for _, tok := range tokens {
		cur, err = f.NamespaceByID(ctx, tok, ns.ForgeNamespaceID)
		if !errors.Is(err, forge.ErrNotFound) && !errors.Is(err, forge.ErrUnauthorized) {
			break
		}
	}
	return cur, err
}

// RefreshGitLab re-reads enabled GitLab namespaces by ID to verify their paths (spec 8.2).
func (s *Service) RefreshGitLab(ctx context.Context) {
	nss, err := s.Store.ListNamespaces(ctx)
	if err != nil {
		s.Log.Error("gitlab namespace refresh", "err", err)
		return
	}
	for _, ns := range nss {
		if !s.isGitLab(ns.Forge) {
			continue
		}
		f := s.Forges[ns.Forge]
		cur, err := s.namespaceByID(ctx, f, ns)
		switch {
		case errors.Is(err, forge.ErrNotFound), errors.Is(err, forge.ErrUnauthorized):
			s.Log.Warn("GitLab namespace path could not be verified; keeping its ID enabled", "forge", ns.Forge, "path", ns.Path, "id", ns.ForgeNamespaceID)
			if err := s.Store.SetNamespaceChecked(ctx, db.SetNamespaceCheckedParams{ID: ns.ID, Path: ns.Path}); err != nil {
				s.Log.Error("clearing GitLab namespace path verification", "err", err)
			}
		case err != nil:
			s.Log.Warn("gitlab namespace refresh failed; will retry", "forge", ns.Forge, "path", ns.Path, "err", err)
		case !strings.EqualFold(cur.Path, ns.Path):
			s.Log.Warn("disabling GitLab namespace: its path changed; re-enable it under the new path if intended",
				"forge", ns.Forge, "old_path", ns.Path, "new_path", cur.Path, "id", ns.ForgeNamespaceID)
			_ = s.Store.DeleteNamespace(ctx, ns.ID)
		default:
			_ = s.Store.SetNamespaceChecked(ctx, db.SetNamespaceCheckedParams{Path: ns.Path, CheckedAt: store.Ptr(s.Now().Unix()), ID: ns.ID})
		}
	}
}

func (s *Service) AuthorizeDisable(ctx context.Context, acc db.Account, ref string) (db.Namespace, error) {
	ns, err := s.enabled(ctx, ref)
	if err != nil {
		return ns, err
	}
	return ns, s.mayDisable(ctx, acc, ns)
}

// mayDisable is AuthorizeDisable's check of an enabled namespace: server admins, and accounts with
// an identity that is a current owner/admin of the namespace on the forge, whether or not that
// identity is a member.
func (s *Service) mayDisable(ctx context.Context, acc db.Account, ns db.Namespace) error {
	if acc.Role == accounts.RoleAdmin {
		return nil
	}
	ref := ns.Forge + "/" + ns.Path
	if _, ok := s.Forges[ns.Forge]; !ok {
		return apierr.Forbidden("forbidden", "only server admins can disable namespaces of unconfigured forges")
	}
	isAdmin, err := s.Creds.HasNamespaceAdmin(ctx, acc.ID, ns.Forge, ref,
		forge.Namespace{ID: ns.ForgeNamespaceID, Path: ns.Path, Kind: ns.Kind})
	if err != nil {
		return err
	}
	if !isAdmin {
		return apierr.Forbidden("not_namespace_admin", "only server admins and current owners/admins of %s can disable it", ref)
	}
	return nil
}

// CanDisable reports whether AuthorizeDisable would let the account disable the enabled namespace.
// The answer is cached like a member's status; a failed check answers no and isn't cached.
func (s *Service) CanDisable(ctx context.Context, acc db.Account, ns db.Namespace) bool {
	if can, known := s.knownDisabler(acc, ns); known {
		return can
	}
	k := disableKey{ns.ID, acc.ID}
	err := s.mayDisable(ctx, acc, ns)
	var e *apierr.Error
	if err != nil && (!errors.As(err, &e) || e.Status != http.StatusForbidden) {
		return false // the forge couldn't be asked; the action reports why
	}
	s.disablers.Set(k, err == nil)
	return err == nil
}

// CanDisableAll is CanDisable for several namespaces. It asks the forges about those that aren't cached
// concurrently.
func (s *Service) CanDisableAll(ctx context.Context, acc db.Account, nss []db.Namespace) []bool {
	out := make([]bool, len(nss))
	var ask []int // indexes of nss
	var hosts []string
	for i, ns := range nss {
		can, known := s.knownDisabler(acc, ns)
		if !known {
			ask, hosts = append(ask, i), append(hosts, ns.Forge)
		}
		out[i] = can
	}
	s.Creds.Concurrently(ctx, acc.ID, hosts, func(n int) {
		out[ask[n]] = s.CanDisable(ctx, acc, nss[ask[n]])
	})
	return out
}

// knownDisabler answers CanDisable without asking the forge: for server admins, and from the cache.
func (s *Service) knownDisabler(acc db.Account, ns db.Namespace) (can, known bool) {
	if acc.Role == accounts.RoleAdmin {
		return true, true
	}
	return s.disablers.Get(disableKey{ns.ID, acc.ID})
}
