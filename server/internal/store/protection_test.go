package store

import (
	"context"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Existing deploy tokens become project tokens in place (spec 11.5): hashes, expiry and last use
// stay; every token gets preview:deploy and only production tokens also production:deploy.
func TestProtectionMigratesTokens(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacyDB(t, dir, 8, `
        INSERT INTO projects (id, stable_id, forge, forge_repo_id, repo_path, namespace_id, namespace_path, name, created_at, updated_at)
            VALUES (1, 'stable-docs', 'f', '1', 'a/docs', '1', 'a', 'docs', 1, 1);
        INSERT INTO deployments (id, project_id, environment, preview_number, status, created_at) VALUES
            (10, 1, 'production', NULL, 'active', 1), (11, 1, 'pr-7', 7, 'active', 1);
        UPDATE projects SET active_deployment_id = 10 WHERE id = 1;
        INSERT INTO previews (project_id, number, active_deployment_id, created_at, updated_at) VALUES (1, 7, 11, 1, 1);
		INSERT INTO accounts (id, name, role, created_at) VALUES (1, 'alice', 'admin', 1);
		INSERT INTO deploy_tokens (id, token_hash, forge, forge_repo_id, repo_path, namespace_id, namespace_path, description,
			allow_production, created_by, created_at, expires_at, last_used_at) VALUES
			(1, 'h1', 'f', '1', 'a/docs', '1', 'a', 'previews', 0, 1, 1, NULL, NULL),
			(2, 'h2', 'f', '1', 'a/docs', '1', 'a', 'production', 1, 1, 2, 500, 3);
	`)
	for _, stage := range []string{"upgrade", "restart"} {
		t.Run(stage, func(t *testing.T) {
			s := open(t, dir)
			prod := must(s.ResolveProductionByName(ctx, "docs"))(t)
			preview := must(s.ResolvePreviewByName(ctx, db.ResolvePreviewByNameParams{Name: "docs", Number: 7}))(t)
			if prod.DeploymentID != 10 || preview.DeploymentID != 11 {
				t.Fatalf("changed active deployments: production %d preview %d", prod.DeploymentID, preview.DeploymentID)
			}
			if rows := must(s.ListProjectAccessPolicies(ctx, prod.ProjectID))(t); len(rows) != 0 {
				t.Fatalf("expected both environments to inherit server defaults, got %+v", rows)
			}
			checkMigratedTokens(t, s)
		})
	}
}

func checkMigratedTokens(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	want := map[string]struct {
		scopes  string
		expires *int64
	}{"h1": {"preview:deploy", nil}, "h2": {"preview:deploy production:deploy", new(int64(500))}}
	for hash, w := range want {
		tok := must(s.GetDeployTokenByHash(ctx, hash))(t)
		if tok.Scopes != w.scopes || tok.PreviewNumber != nil || (tok.ExpiresAt == nil) != (w.expires == nil) ||
			(w.expires != nil && *tok.ExpiresAt != *w.expires) {
			t.Fatalf("migrated %s: %+v", hash, tok)
		}
	}
	if tok := must(s.GetDeployTokenByHash(ctx, "h2"))(t); tok.LastUsedAt == nil || *tok.LastUsedAt != 3 || tok.Description != "production" {
		t.Fatalf("migration lost data: %+v", tok)
	}
}
