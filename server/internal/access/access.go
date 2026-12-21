// Package access stores and resolves the live protection policies of environments (spec 11.1,
// 11.2, ADR-0011). Policies are kept apart from deployments and resolved on every request, so a
// change applies without a deployment and an upload can't undo it.
package access

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/access/passwords"
	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/secretbox"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Modes and sources, see apitypes.
const (
	Inherit  = apitypes.AccessInherit
	Public   = apitypes.AccessPublic
	Private  = apitypes.AccessPrivate
	Password = apitypes.AccessPassword

	SourceServer  = apitypes.AccessSourceServer
	SourceProject = apitypes.AccessSourceProject
	SourcePreview = apitypes.AccessSourcePreview
)

// Targets of access_policies rows.
const (
	TargetProduction = "production" // the project's production
	TargetPreviews   = "previews"   // the project's preview default
	TargetPreview    = "preview"    // one pull/merge request
)

// Defaults are the server's default modes (public or private).
type Defaults struct {
	Production string
	Previews   string
}

// Policy is the effective protection of an environment.
type Policy struct {
	Mode   string           // Public, Private or Password
	Source string           // SourceServer, SourceProject or SourcePreview
	Row    *db.AccessPolicy // the row that decides it; nil for a server default
	// serverTarget is TargetProduction or TargetPreviews for a server default.
	serverTarget string
}

// Protected reports whether the environment needs credentials.
func (p Policy) Protected() bool { return p.Mode != Public }

// Key identifies the policy and its revision, scoped to the project for server defaults. Grants
// record it, and are only accepted while the environment still resolves to the same key: a
// rewritten, rotated, reset or recreated policy has another one.
func (p Policy) Key(projectStableID string) string {
	if p.Row != nil {
		return "r:" + p.Row.Revision
	}
	return "s:" + projectStableID + ":" + p.serverTarget + ":" + p.Mode
}

// Resolve picks an environment's effective policy (preview 0: production) from the project's
// policy rows: production → server production default; a PR → its override → the project's preview
// default → the server preview default.
func Resolve(d Defaults, rows []db.AccessPolicy, preview int) Policy {
	if preview == 0 {
		if r := findRow(rows, TargetProduction, 0); r != nil {
			return Policy{Mode: r.Mode, Source: SourceProject, Row: r}
		}
		return Policy{Mode: d.Production, Source: SourceServer, serverTarget: TargetProduction}
	}
	if r := findRow(rows, TargetPreview, preview); r != nil {
		return Policy{Mode: r.Mode, Source: SourcePreview, Row: r}
	}
	return previewDefault(d, findRow(rows, TargetPreviews, 0))
}

// findRow returns the row of target (and of PR n for TargetPreview) among rows, or nil.
func findRow(rows []db.AccessPolicy, target string, n int) *db.AccessPolicy {
	for i := range rows {
		if rows[i].Target == target && rows[i].PreviewNumber == int64(n) {
			return &rows[i]
		}
	}
	return nil
}

func previewDefault(d Defaults, r *db.AccessPolicy) Policy {
	if r != nil {
		return Policy{Mode: r.Mode, Source: SourceProject, Row: r}
	}
	return Policy{Mode: d.Previews, Source: SourceServer, serverTarget: TargetPreviews}
}

// Service manages policies.
type Service struct {
	Store *store.Store
	Cfg   *config.Server
	Log   *slog.Logger
	Now   func() time.Time
	// HashParams overrides the Argon2id parameters (tests). Nil: passwords.Default.
	HashParams *passwords.Params
}

// Defaults returns the server's default modes.
func (s *Service) Defaults() Defaults {
	return Defaults{Production: s.Cfg.Access.Production.Default, Previews: s.Cfg.Access.Previews.Default}
}

// Environment returns the live policy of a project's production (preview 0) or of one preview.
func (s *Service) Environment(ctx context.Context, q *db.Queries, projectID int64, preview int) (Policy, error) {
	rows, err := q.ListEnvironmentAccessPolicies(ctx, db.ListEnvironmentAccessPoliciesParams{ProjectID: projectID, PreviewNumber: int64(preview)})
	if err != nil {
		return Policy{}, err
	}
	return Resolve(s.Defaults(), rows, preview), nil
}

// EffectiveMode returns an environment's effective mode.
func (s *Service) EffectiveMode(ctx context.Context, projectID int64, preview int) (string, error) {
	p, err := s.Environment(ctx, s.Store.Queries, projectID, preview)
	return p.Mode, err
}

// Update is a validated access update with its password already hashed.
type Update struct {
	Mode      string
	hash      string
	Generated string // the password the server generated, shown once
}

// Prepare validates an update and hashes its password. It runs before the transaction that applies
// the update, because hashing is slow.
func (s *Service) Prepare(ctx context.Context, u apitypes.AccessUpdate) (Update, error) {
	if !apitypes.ValidAccessMode(u.Mode) {
		return Update{}, apierr.BadRequest("invalid_access_mode", "access mode must be inherit, public, private or password, got %q", u.Mode)
	}
	out := Update{Mode: u.Mode}
	if u.Mode != Password {
		if u.Password != "" || u.GeneratePassword {
			return out, apierr.BadRequest("password_not_allowed", "only access mode password takes a password")
		}
		return out, nil
	}
	pw := u.Password
	switch {
	case pw != "" && u.GeneratePassword:
		return out, apierr.BadRequest("conflicting_password_sources", "give a password or ask for a generated one, not both")
	case u.GeneratePassword:
		pw = passwords.Generate()
		out.Generated = pw
	case pw == "":
		return out, apierr.BadRequest("password_required", "access mode password needs a new password").
			WithHint("Give one, or ask the server to generate one (--generate-password).")
	default:
		if err := passwords.Validate(pw); err != nil {
			return out, err
		}
	}
	params := passwords.Default
	if s.HashParams != nil {
		params = *s.HashParams
	}
	var err error
	out.hash, err = passwords.HashWith(ctx, pw, params)
	return out, err
}

// Target is one policy slot of a project.
type Target struct {
	Kind    string // TargetProduction, TargetPreviews or TargetPreview
	Preview int    // the PR of a TargetPreview
}

// policy is the policy the target is bound to, given the project's rows: an environment's effective
// policy, or for the preview default the policy of a PR without an override.
func (t Target) policy(d Defaults, rows []db.AccessPolicy) Policy {
	if t.Kind == TargetPreviews {
		return previewDefault(d, findRow(rows, TargetPreviews, 0))
	}
	return Resolve(d, rows, t.Preview)
}

// ValidPreview checks the number of a PR policy.
func ValidPreview(n int64) error {
	if !apitypes.ValidPreviewNumber(n) {
		return apierr.BadRequest("invalid_preview", "the pull/merge request number must be between 1 and %d", apitypes.MaxPreviewNumber)
	}
	return nil
}

// effective is the policy a target's grants are bound to. For the preview default it is the policy
// of a PR without an override.
func (s *Service) effective(ctx context.Context, q *db.Queries, projectID int64, t Target) (Policy, error) {
	var rows []db.AccessPolicy
	if t.Kind == TargetPreviews {
		r, err := q.GetAccessPolicy(ctx, db.GetAccessPolicyParams{ProjectID: projectID, Target: TargetPreviews})
		switch {
		case err == nil:
			rows = append(rows, r)
		case !store.IsNotFound(err):
			return Policy{}, err
		}
	} else {
		var err error
		rows, err = q.ListEnvironmentAccessPolicies(ctx, db.ListEnvironmentAccessPoliciesParams{ProjectID: projectID, PreviewNumber: int64(t.Preview)})
		if err != nil {
			return Policy{}, err
		}
	}
	return t.policy(s.Defaults(), rows), nil
}

// Apply writes an update in the caller's transaction. Grants of the policy it replaces end in the
// same transaction: a rotated password, a mode change or a reset never leaves an old grant valid.
// by names the account for the log.
func (s *Service) Apply(ctx context.Context, q *db.Queries, p db.Project, t Target, u Update, by string) error {
	key := db.GetAccessPolicyParams{ProjectID: p.ID, Target: t.Kind, PreviewNumber: int64(t.Preview)}
	before, err := s.effective(ctx, q, p.ID, t)
	if err != nil {
		return err
	}
	old, err := q.GetAccessPolicy(ctx, key)
	exists := err == nil
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	now := s.Now()
	switch {
	case u.Mode == Inherit:
		if exists {
			if _, err := q.DeleteAccessPolicy(ctx, db.DeleteAccessPolicyParams(key)); err != nil {
				return err
			}
		}
	case exists && old.Mode == u.Mode && u.Mode != Password:
		// Unchanged: grants stay valid.
	default:
		var pending *int64
		if t.Kind == TargetPreview {
			if _, err := q.GetPreview(ctx, db.GetPreviewParams{ProjectID: p.ID, Number: int64(t.Preview)}); store.IsNotFound(err) {
				pending = store.Ptr(now.Add(s.Cfg.Previews.TTL.D()).Unix())
			} else if err != nil {
				return err
			}
		}
		var hash *string
		if u.Mode == Password {
			if u.hash == "" {
				return errors.New("access: password update without a hash")
			}
			hash = &u.hash
		}
		created := now.Unix()
		if exists {
			created = old.CreatedAt
		}
		if _, err := q.UpsertAccessPolicy(ctx, db.UpsertAccessPolicyParams{
			ProjectID: p.ID, Target: t.Kind, PreviewNumber: int64(t.Preview), Mode: u.Mode, PasswordHash: hash,
			Revision: secretbox.RandomID(16), PendingUntil: pending, CreatedAt: created, UpdatedAt: now.Unix(),
		}); err != nil {
			return err
		}
	}
	after, err := s.effective(ctx, q, p.ID, t)
	if err != nil {
		return err
	}
	if oldKey := before.Key(p.StableID); oldKey != after.Key(p.StableID) {
		if err := s.revokeReplaced(ctx, q, p, t, before, oldKey); err != nil {
			return err
		}
	}
	base := []any{"project", p.Name, "target", t.Kind, "by", by}
	if t.Kind == TargetPreview {
		base = append(base, "preview", t.Preview)
	}
	s.Log.Info("access policy changed", append(slices.Clip(base), "mode", u.Mode, "effective", after.Mode)...)
	if u.Mode == Password {
		s.Log.Info("access password set", append(slices.Clip(base), "generated", u.Generated != "")...)
	}
	return nil
}

// revokeReplaced ends the authorizations an update took away. A policy that only this target used
// (production, the preview default for its inheritors, a PR's own override) is revoked everywhere.
// A PR that leaves a policy it shared with other PRs by getting its own override only loses its own
// local sessions: the siblings and the shared central password grants stay valid.
func (s *Service) revokeReplaced(ctx context.Context, q *db.Queries, p db.Project, t Target, before Policy, oldKey string) error {
	if t.Kind == TargetPreview && before.Source != SourcePreview {
		_, err := q.DeleteEnvironmentPolicySessions(ctx, db.DeleteEnvironmentPolicySessionsParams{
			ProjectID: p.ID, PreviewNumber: int64(t.Preview), PolicyKey: oldKey,
		})
		return err
	}
	return RevokeGrants(ctx, q, oldKey)
}

// RevokeGrants ends every viewer session and central password grant issued for a policy key.
func RevokeGrants(ctx context.Context, q *db.Queries, key string) error {
	if _, err := q.DeleteViewerSessionsByPolicy(ctx, key); err != nil {
		return err
	}
	_, err := q.DeleteViewerPasswordGrantsByPolicy(ctx, key)
	return err
}

// DeletePreviewState removes what belongs to one PR besides its deployments: its policy override and
// the grants issued for it, viewer sessions on its host and the project tokens bound to it (spec
// 11.2). A reopened PR starts with inheritance.
func DeletePreviewState(ctx context.Context, q *db.Queries, p db.Project, n int) error {
	row, err := q.DeleteAccessPolicy(ctx, db.DeleteAccessPolicyParams{ProjectID: p.ID, Target: TargetPreview, PreviewNumber: int64(n)})
	switch {
	case err == nil:
		if err := RevokeGrants(ctx, q, Policy{Row: &row}.Key(p.StableID)); err != nil {
			return err
		}
	case !store.IsNotFound(err):
		return err
	}
	if err := q.DeleteEnvironmentViewerTransactions(ctx, db.DeleteEnvironmentViewerTransactionsParams{ProjectID: p.ID, PreviewNumber: int64(n)}); err != nil {
		return err
	}
	if _, err := q.DeleteEnvironmentViewerSessions(ctx, db.DeleteEnvironmentViewerSessionsParams{ProjectID: p.ID, PreviewNumber: int64(n)}); err != nil {
		return err
	}
	_, err = q.DeletePreviewProjectTokens(ctx, db.DeletePreviewProjectTokensParams{Forge: p.Forge, ForgeRepoID: p.ForgeRepoID, PreviewNumber: store.Ptr(int64(n))})
	return err
}

// ExpirePendingPreview rechecks the deadline in the same transaction as cleanup or activation.
func ExpirePendingPreview(ctx context.Context, q *db.Queries, projectID, number, now int64) error {
	row, err := q.GetAccessPolicy(ctx, db.GetAccessPolicyParams{ProjectID: projectID, Target: TargetPreview, PreviewNumber: number})
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.PendingUntil == nil || *row.PendingUntil > now {
		return nil
	}
	p, err := q.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	return DeletePreviewState(ctx, q, p, int(number))
}

// GC removes PR overrides that never saw a deployment within the preview TTL, with their grants and
// PR-bound tokens, and PR-bound tokens whose PR never deployed.
func (s *Service) GC(ctx context.Context) {
	now := s.Now()
	expired, err := s.Store.ListExpiredPendingAccessPolicies(ctx, store.Ptr(now.Unix()))
	if err != nil {
		s.Log.Error("gc: listing pending access policies", "err", err)
	}
	for _, row := range expired {
		err := s.Store.Tx(ctx, func(q *db.Queries) error {
			return ExpirePendingPreview(ctx, q, row.ProjectID, row.PreviewNumber, now.Unix())
		})
		if err != nil {
			s.Log.Error("gc: removing a pending access policy", "project_id", row.ProjectID, "preview", row.PreviewNumber, "err", err)
		} else {
			s.Log.Info("gc: pending preview access expired", "project_id", row.ProjectID, "preview", row.PreviewNumber)
		}
	}
	if n, err := s.Store.DeleteOrphanPreviewTokens(ctx, now.Add(-s.Cfg.Previews.TTL.D()).Unix()); err != nil {
		s.Log.Error("gc: removing PR-bound tokens", "err", err)
	} else if n > 0 {
		s.Log.Info("gc: PR-bound project tokens of PRs that never deployed revoked", "count", n)
	}
}

// View describes one target for the API. rows are the project's policy rows.
func (s *Service) View(rows []db.AccessPolicy, t Target) apitypes.EnvironmentAccess {
	row := findRow(rows, t.Kind, t.Preview)
	eff := t.policy(s.Defaults(), rows)
	v := apitypes.EnvironmentAccess{Configured: Inherit, Effective: eff.Mode, Source: eff.Source}
	if row != nil {
		v.Configured = row.Mode
		v.UpdatedAt = store.TimePtr(&row.UpdatedAt)
		if row.PendingUntil != nil {
			v.Pending = true
			v.PendingExpiresAt = store.TimePtr(row.PendingUntil)
		}
	}
	return v
}
