package deploy

import (
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/server/internal/oidc"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestResolveTarget(t *testing.T) {
	push := &oidc.Identity{Ref: "refs/heads/main"}
	pr7 := &oidc.Identity{Ref: "refs/pull/7/merge", PRNumber: 7, PullRequest: true}
	prNoNumber := &oidc.Identity{Ref: "refs/heads/x", PullRequest: true}
	glPush := &oidc.Identity{Ref: "refs/heads/main", PipelineSource: "push", PRNumberFromRequest: true}
	glMR := &oidc.Identity{Ref: "refs/heads/x", PipelineSource: "merge_request_event", PRNumberFromRequest: true, PullRequest: true, MergeRequestPipeline: true}
	glExternal := &oidc.Identity{Ref: "refs/heads/x", PipelineSource: "external_pull_request_event", PRNumberFromRequest: true, PullRequest: true}
	previewToken := &db.DeployToken{Scopes: "preview:deploy"}
	prodToken := &db.DeployToken{Scopes: "preview:deploy production:deploy"}

	for _, tt := range []struct {
		name   string
		caller Caller
		target string
		n      int
		want   int
		code   string
	}{
		{"push auto", Caller{CI: push}, "", 0, 0, ""},
		{"push preview", Caller{CI: push}, apitypes.DeployTargetPreview, 3, 0, "preview_not_allowed"},
		{"pr auto", Caller{CI: pr7}, "", 0, 7, ""},
		{"pr production", Caller{CI: pr7}, apitypes.DeployTargetProduction, 0, 0, "production_from_pr"},
		{"pr other number", Caller{CI: pr7}, "", 8, 0, "preview_mismatch"},
		{"pr without number", Caller{CI: prNoNumber}, "", 0, 0, "preview_not_allowed"},
		{"gitlab push", Caller{CI: glPush}, "", 0, 0, ""},
		{"gitlab push preview", Caller{CI: glPush}, "", 4, 0, "preview_not_allowed"},
		{"gitlab mr preview", Caller{CI: glMR}, "", 4, 4, ""},
		{"gitlab mr preview without iid", Caller{CI: glMR}, apitypes.DeployTargetPreview, 0, 0, "invalid_preview"},
		{"gitlab mr production", Caller{CI: glMR}, "", 0, 0, "production_from_pr"},
		{"gitlab external pr preview", Caller{CI: glExternal}, "", 4, 0, "preview_not_allowed"},
		{"gitlab external pr production", Caller{CI: glExternal}, "", 0, 0, "production_from_pr"},
		{"token preview", Caller{Token: previewToken}, "", 5, 5, ""},
		{"token production", Caller{Token: previewToken}, "", 0, 0, "production_not_allowed"},
		{"token preview without number", Caller{Token: prodToken}, apitypes.DeployTargetPreview, 0, 0, "invalid_preview"},
		{"production token", Caller{Token: prodToken}, "", 0, 0, ""},
		{"bad target", Caller{CI: push}, "staging", 0, 0, "invalid_target"},
		{"negative preview", Caller{CI: push}, "", -1, 0, "invalid_preview"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveTarget(tt.caller, apitypes.DeployRequest{Target: tt.target, Preview: tt.n})
			if tt.code != "" {
				if e, ok := apierr.As(err); !ok || e.Code != tt.code {
					t.Fatalf("got %d, %v; want %s", got, err, tt.code)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %d, %v; want %d", got, err, tt.want)
			}
		})
	}
}
