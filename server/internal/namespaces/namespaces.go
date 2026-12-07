// Package namespaces manages enabled namespaces and their members: personal auto-enable, org/group
// enable (or join) with a live owner/admin check, leave, disable, the deploy-time check, and the daily
// GitLab path refresh (spec 2.3, 8.2, ADR-0009).
package namespaces

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// ProjectDeleter deletes a project and its files (implemented by the deploy service).
type ProjectDeleter interface {
	DeleteProject(ctx context.Context, p db.Project) error
}

// Service manages namespaces.
type Service struct {
	Store    *store.Store
	Forges   forge.Registry
	Accounts *accounts.Service
	Projects ProjectDeleter
	Log      *slog.Logger
	Now      func() time.Time

	mu       sync.Mutex
	statuses map[memberKey]memberEntry
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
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
			Forge: f.Host(), ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: "user", EnabledBy: &accountID, EnabledAt: s.now().Unix(),
		})
		if err != nil {
			return err
		}
		_, err = q.AddNamespaceMember(ctx, db.AddNamespaceMemberParams{NamespaceID: row.ID, IdentityID: identityID, JoinedAt: s.now().Unix()})
		return err
	})
}

// Results of Enable.
const (
	Enabled       = "enabled"        // the namespace is new on this server
	Joined        = "joined"         // it was enabled already; the caller's identities joined it
	AlreadyMember = "already_member" // nothing changed
)

// EnableResult is what Enable did.
type EnableResult struct {
	Namespace db.Namespace
	Result    string
}

// Enable enables an org/group (or the caller's own user namespace) after a live forge check, or
// joins it when it's enabled already. Every one of the caller's identities on the forge that is an
// owner/admin of it becomes a member (ADR-0009).
func (s *Service) Enable(ctx context.Context, acc db.Account, ref string) (EnableResult, error) {
	host, path, err := ParseRef(ref)
	if err != nil {
		return EnableResult{}, err
	}
	f, ok := s.Forges[host]
	if !ok {
		return EnableResult{}, apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host)
	}
	creds, credErr := s.Accounts.ForgeTokens(ctx, acc.ID, host)
	if len(creds) == 0 {
		return EnableResult{}, credErr
	}
	var ns forge.Namespace
	found := false
	var admins []int64 // identities that proved they're an owner/admin
	for _, c := range creds {
		cur, err := f.Namespace(ctx, c.Token, path)
		if errors.Is(err, forge.ErrNotFound) {
			continue
		}
		if err != nil {
			return EnableResult{}, apierr.BadGateway("forge_error", "looking up %s/%s failed: %v", host, path, err)
		}
		ns, found = cur, true
		ok, err := f.IsNamespaceAdmin(ctx, c.Token, c.User, cur)
		if err != nil {
			return EnableResult{}, apierr.BadGateway("forge_error", "checking your role in %s/%s failed: %v", host, path, err)
		}
		if ok {
			admins = append(admins, c.IdentityID)
		}
	}
	if len(admins) == 0 && credErr != nil {
		return EnableResult{}, credErr // an identity we couldn't use might be the admin
	}
	if !found {
		return EnableResult{}, apierr.NotFound("namespace_not_found", "%s/%s doesn't exist (or you can't see it)", host, path)
	}
	if len(admins) == 0 {
		return EnableResult{}, apierr.Forbidden("not_namespace_admin", "you must be an owner/admin of %s/%s on %s to enable it", host, ns.Path, host).
			WithHint("%s", adminHint(f.Type()))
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
			Forge: host, ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: ns.Kind, EnabledBy: &acc.ID, EnabledAt: s.now().Unix(),
		}); err != nil {
			return err
		}
		var added int64
		for _, id := range admins {
			n, err := q.AddNamespaceMember(ctx, db.AddNamespaceMemberParams{NamespaceID: res.Namespace.ID, IdentityID: id, JoinedAt: s.now().Unix()})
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
	if ns.Kind == "user" {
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

// RemoveMember removes one member identity ("<host>/<username>") from a namespace. Admins only.
// A personal namespace that loses its member is disabled; an org may be orphaned.
func (s *Service) RemoveMember(ctx context.Context, acc db.Account, ref, identity string) (MembershipChange, error) {
	if acc.Role != accounts.RoleAdmin {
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
			res.Disabled = n > 0 && ns.Kind == "user"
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
	MemberOwner      = "owner"
	MemberNotOwner   = "not_owner"
	MemberUnverified = "unverified" // no usable token, or the forge couldn't be asked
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

type memberEntry struct {
	status  string
	expires time.Time
}

// Members returns every namespace's members by namespace row ID, each checked live on the forge.
func (s *Service) Members(ctx context.Context) (map[int64][]Member, error) {
	nss, err := s.Store.ListNamespaces(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]db.Namespace, len(nss))
	for _, ns := range nss {
		byID[ns.ID] = ns
	}
	rows, err := s.Store.ListNamespaceMembers(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Member{}
	for _, r := range rows {
		m := Member{
			IdentityID: r.IdentityID, Forge: r.Forge, Username: r.Username, AccountID: r.AccountID,
			AccountName: r.AccountName, JoinedAt: r.JoinedAt,
		}
		m.Status = s.memberStatus(ctx, byID[r.NamespaceID], r.IdentityID)
		out[r.NamespaceID] = append(out[r.NamespaceID], m)
	}
	return out, nil
}

// memberStatus checks, live and cached, whether a member identity still owns/administers the namespace.
func (s *Service) memberStatus(ctx context.Context, ns db.Namespace, identityID int64) string {
	k := memberKey{ns.ID, identityID}
	s.mu.Lock()
	if e, ok := s.statuses[k]; ok && s.now().Before(e.expires) {
		s.mu.Unlock()
		return e.status
	}
	s.mu.Unlock()
	f, ok := s.Forges[ns.Forge]
	if !ok {
		return MemberUnverified
	}
	ident, err := s.Store.GetIdentityByID(ctx, identityID)
	if err != nil {
		return MemberUnverified
	}
	c, err := s.Accounts.IdentityToken(ctx, ident)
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
	s.mu.Lock()
	if s.statuses == nil {
		s.statuses = map[memberKey]memberEntry{}
	}
	s.statuses[k] = memberEntry{status, s.now().Add(memberTTL)}
	s.mu.Unlock()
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
	host, path, err := ParseRef(ref)
	if err != nil {
		return 0, err
	}
	ns, err := s.Store.GetNamespaceByPath(ctx, db.GetNamespaceByPathParams{Forge: host, Path: path})
	if store.IsNotFound(err) {
		return 0, apierr.NotFound("namespace_not_found", "%s/%s is not enabled", host, path)
	}
	if err != nil {
		return 0, err
	}
	if acc.Role != accounts.RoleAdmin {
		f, ok := s.Forges[host]
		if !ok {
			return 0, apierr.Forbidden("forbidden", "only server admins can disable namespaces of unconfigured forges")
		}
		creds, credErr := s.Accounts.ForgeTokens(ctx, acc.ID, host)
		if len(creds) == 0 {
			return 0, credErr
		}
		isAdmin := false
		for _, c := range creds {
			ok, err := f.IsNamespaceAdmin(ctx, c.Token, c.User, forge.Namespace{ID: ns.ForgeNamespaceID, Path: ns.Path, Kind: ns.Kind})
			if err != nil {
				return 0, apierr.BadGateway("forge_error", "checking your role in %s failed: %v", ref, err)
			}
			if ok {
				isAdmin = true
				break
			}
		}
		if !isAdmin {
			if credErr != nil {
				return 0, credErr
			}
			return 0, apierr.Forbidden("not_namespace_admin", "only server admins and current owners/admins of %s can disable it", ref)
		}
	}
	deleted := 0
	if deleteProjects {
		projects, err := s.ProjectsIn(ctx, ns)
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

// ProjectsIn lists the projects belonging to a namespace (including GitLab subgroups).
func (s *Service) ProjectsIn(ctx context.Context, ns db.Namespace) ([]db.Project, error) {
	all, err := s.Store.ListForgeProjects(ctx, ns.Forge)
	if err != nil {
		return nil, err
	}
	gitlab := s.isGitLab(ns.Forge)
	var out []db.Project
	for _, p := range all {
		if (gitlab && oidc.MatchesGitLabNamespace(p.NamespacePath, ns.Path)) || (!gitlab && p.NamespaceID == ns.ForgeNamespaceID) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) isGitLab(host string) bool {
	f, ok := s.Forges[host]
	return ok && f.Type() == config.ForgeGitLab
}

// Allowed reports whether a repository's namespace is enabled (spec 3.3 rule 1). Namespaces are
// matched by immutable ID, except on GitLab where an enabled group also covers its subgroups by path.
func (s *Service) Allowed(ctx context.Context, forgeHost, nsID, nsPath string) (bool, error) {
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
			if c, err := s.Accounts.IdentityToken(ctx, m); err == nil {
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
			_ = s.Store.SetNamespaceChecked(ctx, db.SetNamespaceCheckedParams{Path: ns.Path, CheckedAt: store.Ptr(s.now().Unix()), ID: ns.ID})
		}
	}
}
