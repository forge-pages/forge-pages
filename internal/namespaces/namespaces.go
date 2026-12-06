// Package namespaces manages enabled namespaces: personal auto-enable, org/group enable with a live
// owner/admin check, disable, the deploy-time check, and the daily GitLab path refresh (spec 2.3, 8.2).
package namespaces

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/internal/accounts"
	"github.com/forge-pages/forge-pages/internal/apierr"
	"github.com/forge-pages/forge-pages/internal/config"
	"github.com/forge-pages/forge-pages/internal/forge"
	"github.com/forge-pages/forge-pages/internal/oidc"
	"github.com/forge-pages/forge-pages/internal/store"
	"github.com/forge-pages/forge-pages/internal/store/db"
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

// EnablePersonal enables the user's own namespace after a login.
func (s *Service) EnablePersonal(ctx context.Context, f forge.Forge, token string, u forge.User, accountID int64) error {
	ns, err := f.PersonalNamespace(ctx, token, u)
	if err != nil {
		return err
	}
	_, err = s.Store.UpsertNamespace(ctx, db.UpsertNamespaceParams{
		Forge: f.Host(), ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: "user", EnabledBy: &accountID, EnabledAt: s.now().Unix(),
	})
	return err
}

// Enable enables an org/group (or the caller's own user namespace) after a live forge check.
func (s *Service) Enable(ctx context.Context, acc db.Account, ref string) (db.Namespace, error) {
	host, path, err := ParseRef(ref)
	if err != nil {
		return db.Namespace{}, err
	}
	f, ok := s.Forges[host]
	if !ok {
		return db.Namespace{}, apierr.BadRequest("unknown_forge", "forge %q is not configured on this server", host)
	}
	creds, credErr := s.Accounts.ForgeTokens(ctx, acc.ID, host)
	if len(creds) == 0 {
		return db.Namespace{}, credErr
	}
	// Any of the account's identities on the forge may prove it's an owner/admin.
	var ns forge.Namespace
	found, isAdmin := false, false
	for _, c := range creds {
		cur, err := f.Namespace(ctx, c.Token, path)
		if errors.Is(err, forge.ErrNotFound) {
			continue
		}
		if err != nil {
			return db.Namespace{}, apierr.BadGateway("forge_error", "looking up %s/%s failed: %v", host, path, err)
		}
		ns, found = cur, true
		ok, err := f.IsNamespaceAdmin(ctx, c.Token, c.User, cur)
		if err != nil {
			return db.Namespace{}, apierr.BadGateway("forge_error", "checking your role in %s/%s failed: %v", host, path, err)
		}
		if ok {
			isAdmin = true
			break
		}
	}
	if !isAdmin && credErr != nil {
		return db.Namespace{}, credErr // an identity we couldn't use might be the admin
	}
	if !found {
		return db.Namespace{}, apierr.NotFound("namespace_not_found", "%s/%s doesn't exist (or you can't see it)", host, path)
	}
	if !isAdmin {
		return db.Namespace{}, apierr.Forbidden("not_namespace_admin", "you must be an owner/admin of %s/%s on %s to enable it", host, ns.Path, host).
			WithHint("%s", adminHint(f.Type()))
	}
	return s.Store.UpsertNamespace(ctx, db.UpsertNamespaceParams{
		Forge: host, ForgeNamespaceID: ns.ID, Path: ns.Path, Kind: ns.Kind, EnabledBy: &acc.ID, EnabledAt: s.now().Unix(),
	})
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

// namespaceByID reads a namespace by ID with the tokens of the account that enabled it (any of its
// identities on the forge that can see it), or anonymously.
func (s *Service) namespaceByID(ctx context.Context, f forge.Forge, ns db.Namespace) (forge.Namespace, error) {
	var creds []accounts.Cred
	if ns.EnabledBy != nil {
		creds, _ = s.Accounts.ForgeTokens(ctx, *ns.EnabledBy, ns.Forge)
	}
	if len(creds) == 0 {
		creds = []accounts.Cred{{}}
	}
	var cur forge.Namespace
	var err error
	for _, c := range creds {
		cur, err = f.NamespaceByID(ctx, c.Token, ns.ForgeNamespaceID)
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
