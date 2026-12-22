//go:build devseed

package devseed

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/server/internal/accounts"
	"github.com/forge-pages/forge-pages/server/internal/forge"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func init() { Apply = apply }

func apply(ctx context.Context, st *store.Store, section *yaml.Node, log *slog.Logger) error {
	var seed Seed
	if err := section.Decode(&seed); err != nil {
		return fmt.Errorf("devseed: %w", err)
	}
	now := time.Now().Unix()
	far := time.Now().AddDate(10, 0, 0).Unix()
	return st.Tx(ctx, func(q *db.Queries) error {
		existing, err := q.ListAccounts(ctx)
		if err != nil {
			return err
		}
		identities := map[string]int64{} // <forge>/<username> → seeded identity
		for _, a := range seed.Accounts {
			role := a.Role
			if role == "" {
				role = accounts.RoleMember
			}
			var acc *db.Account
			for _, id := range a.Identities {
				if ident, err := q.GetIdentity(ctx, db.GetIdentityParams{Forge: id.Forge, ForgeUserID: id.UserID}); err == nil {
					got, err := q.GetAccount(ctx, ident.AccountID)
					if err != nil {
						return err
					}
					acc = &got
					break
				}
			}
			for i := range existing {
				if acc == nil && strings.EqualFold(existing[i].Name, a.Name) {
					acc = &existing[i]
				}
			}
			newAccount := acc == nil
			if newAccount {
				created, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: a.Name, Role: role, CreatedAt: now})
				if err != nil {
					return err
				}
				acc = &created
				existing = append(existing, created)
			} else if acc.Role != role {
				if err := q.SetAccountRole(ctx, db.SetAccountRoleParams{Role: role, ID: acc.ID}); err != nil {
					return err
				}
			}
			for _, id := range a.Identities {
				ident, err := q.GetIdentity(ctx, db.GetIdentityParams{Forge: id.Forge, ForgeUserID: id.UserID})
				if store.IsNotFound(err) {
					ident, err = q.CreateIdentity(ctx, db.CreateIdentityParams{
						AccountID: acc.ID, Forge: id.Forge, ForgeUserID: id.UserID, Username: id.Username, CreatedAt: now, UpdatedAt: now,
					})
				}
				if err != nil {
					return err
				}
				identities[strings.ToLower(id.Forge+"/"+id.Username)] = ident.ID
			}
			if a.ExpiringSession && newAccount {
				// Display-only fixture. No usable credential leaves the seeder.
				if _, err := q.CreateSession(ctx, db.CreateSessionParams{
					AccountID: acc.ID, TokenHash: secretbox.Hash(secretbox.NewToken(accounts.SessionPrefix)), Client: accounts.ClientCLI, ClientName: "forge-pages CLI v0.5.0",
					CreatedAt: now, LastUsedAt: now, ExpiresAt: now + 3600,
				}); err != nil {
					return err
				}
			}
			for _, tok := range a.Sessions {
				if _, err := q.GetSessionByHash(ctx, secretbox.Hash(tok)); store.IsNotFound(err) {
					if _, err := q.CreateSession(ctx, db.CreateSessionParams{
						Client: accounts.ClientCLI, TokenHash: secretbox.Hash(tok), AccountID: acc.ID, CreatedAt: now, ExpiresAt: far, LastUsedAt: now,
					}); err != nil {
						return err
					}
				}
			}
		}
		for _, n := range seed.Namespaces {
			kind := n.Kind
			if kind == "" {
				kind = forge.KindOrg
			}
			ns, err := q.UpsertNamespace(ctx, db.UpsertNamespaceParams{
				Forge: n.Forge, ForgeNamespaceID: n.ID, Path: n.Path, Kind: kind, EnabledAt: now,
			})
			if err != nil {
				return err
			}
			for _, member := range n.Members {
				id, ok := identities[strings.ToLower(member)]
				if !ok {
					return fmt.Errorf("devseed: namespace %s/%s: member %q is not a seeded identity", n.Forge, n.Path, member)
				}
				if _, err := q.AddNamespaceMember(ctx, db.AddNamespaceMemberParams{NamespaceID: ns.ID, IdentityID: id, JoinedAt: now}); err != nil {
					return err
				}
			}
		}
		for _, project := range seed.Projects {
			_, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Forge: project.Forge, ForgeRepoID: project.ID})
			if err == nil {
				continue
			}
			if !store.IsNotFound(err) {
				return err
			}
			row, err := q.CreateProject(ctx, db.CreateProjectParams{
				Forge: project.Forge, ForgeRepoID: project.ID, RepoPath: project.Namespace + "/" + project.Name,
				NamespaceID: project.NamespaceID, NamespacePath: project.Namespace, Name: project.Name,
				ProductionBranch: "main", CreatedAt: now, UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			switch project.ProductionAccess {
			case "", "public":
			case "private":
				if _, err := q.UpsertAccessPolicy(ctx, db.UpsertAccessPolicyParams{
					ProjectID: row.ID, Target: "production", Mode: "private", Revision: secretbox.NewToken(""), CreatedAt: now, UpdatedAt: now,
				}); err != nil {
					return err
				}
			default:
				return fmt.Errorf("devseed: project %s: production_access must be public or private, not %q", project.Name, project.ProductionAccess)
			}
			if project.PendingPR > 0 {
				until := now + 86400
				_, err = q.UpsertAccessPolicy(ctx, db.UpsertAccessPolicyParams{
					ProjectID: row.ID, Target: "preview", PreviewNumber: project.PendingPR, Mode: "private",
					Revision: secretbox.NewToken(""), PendingUntil: &until, CreatedAt: now, UpdatedAt: now,
				})
				if err != nil {
					return err
				}
			}
		}
		for _, inv := range seed.Invites {
			role := inv.Role
			if role == "" {
				role = accounts.RoleMember
			}
			if _, err := q.GetInviteByHash(ctx, secretbox.Hash(inv.Code)); store.IsNotFound(err) {
				if _, err := q.CreateInvite(ctx, db.CreateInviteParams{CodeHash: secretbox.Hash(inv.Code), Role: role, CreatedAt: now, ExpiresAt: far}); err != nil {
					return err
				}
			}
		}
		log.Warn("devseed applied (development build)", "accounts", len(seed.Accounts), "namespaces", len(seed.Namespaces), "invites", len(seed.Invites))
		return nil
	})
}
