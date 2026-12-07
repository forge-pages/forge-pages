package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/internal/apitypes"
	"github.com/forge-pages/forge-pages/internal/cienv"
)

// call runs an authenticated request and prints JSON when --json is set. It returns raw JSON for formatting.
func call(ctx context.Context, g *Globals, method, path string, in any, out any) error {
	c, err := g.client(true)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := c.Do(ctx, method, path, in, &raw); err != nil {
		return err
	}
	if g.JSON {
		if len(raw) == 0 {
			raw = json.RawMessage("{}")
		}
		_, _ = g.Stdout.Write(append(raw, '\n'))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func date(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func datep(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return date(*t)
}

func confirm(g *Globals, yes bool, prompt string) bool {
	if yes {
		return true
	}
	fmt.Fprintf(g.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y") || strings.EqualFold(strings.TrimSpace(line), "yes")
}

func intArg(s, what string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive number, got %q", what, s)
	}
	return n, nil
}

// ---- namespaces ----

func namespaceCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "namespace", Short: "List, enable, join, leave and disable namespaces (forge users, orgs, groups)", Aliases: []string{"ns"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List enabled namespaces and their members", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out []apitypes.Namespace
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.NamespacesPath, nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, n := range out {
				rows = append(rows, []string{n.Namespace, n.Kind, n.MembersLabel(), accountLabel(n.EnabledBy, n.EnabledByName), date(n.EnabledAt)})
			}
			g.table("NAMESPACE\tKIND\tMEMBERS\tENABLED BY\tENABLED", rows)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "enable <host>/<path>", Short: "Enable an org/group you own or administer on the forge, or join it if it's enabled already", Args: cobra.MaximumNArgs(1),
		Example: "  git pages namespace enable github.com/acme\n  git pages namespace enable gitlab.com/acme/web",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, argPick{Name: "namespace", Hint: "Pass the forge org/group, e.g. github.com/acme (personal namespaces are enabled when you log in)"})
			if err != nil {
				return err
			}
			var n apitypes.Namespace
			if err := call(cmd.Context(), g, http.MethodPost, apitypes.NamespacesPath, map[string]string{"namespace": args[0]}, &n); err != nil || g.JSON {
				return err
			}
			g.printf("%s\n", enableMessage(n))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "leave <host>/<path>", Short: "End your identities' membership of an org/group (the last member leaving orphans it)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.namespaceArg())
			if err != nil {
				return err
			}
			var out apitypes.MembershipChange
			if err := call(cmd.Context(), g, http.MethodDelete, apitypes.MembershipsPath+"/"+escapeSegments(args[0]), nil, &out); err != nil || g.JSON {
				return err
			}
			g.printf("%s\n", membershipMessage("Left "+out.Namespace+".", out))
			return nil
		},
	})
	var del, yes bool
	disable := &cobra.Command{
		Use: "disable <host>/<path>", Short: "Disable a namespace (blocks new deploys; sites keep serving unless --delete-projects)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.namespaceArg())
			if err != nil {
				return err
			}
			if del && !confirm(g, yes, fmt.Sprintf("Delete every project of %s?", args[0])) {
				return fmt.Errorf("aborted")
			}
			path := apitypes.NamespacesPath + "/" + escapeSegments(args[0])
			if del {
				path += "?delete_projects=true"
			}
			var out struct {
				Deleted int `json:"deleted_projects"`
			}
			if err := call(cmd.Context(), g, http.MethodDelete, path, nil, &out); err != nil {
				return err
			}
			g.printf("Disabled %s.", args[0])
			if del {
				g.printf(" Deleted %d project(s).", out.Deleted)
			}
			g.printf("\n")
			return nil
		},
	}
	disable.Flags().BoolVar(&del, "delete-projects", false, "also delete the namespace's projects")
	disable.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(disable)
	cmd.AddCommand(namespaceMemberCmd(g))
	return cmd
}

func namespaceMemberCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage namespace members (admins)", Aliases: []string{"members"}}
	cmd.AddCommand(&cobra.Command{
		Use: "remove <host>/<path> <host>/<username>", Short: "Remove a member identity from a namespace (admins)", Args: cobra.MaximumNArgs(2),
		Example: "  git pages namespace member remove github.com/acme github.com/alice-work",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.namespaceArg(), g.memberArg())
			if err != nil {
				return err
			}
			path := apitypes.MembershipsPath + "/" + escapeSegments(args[0]) + "?identity=" + url.QueryEscape(args[1])
			var out apitypes.MembershipChange
			if err := call(cmd.Context(), g, http.MethodDelete, path, nil, &out); err != nil || g.JSON {
				return err
			}
			g.printf("%s\n", membershipMessage("Removed "+args[1]+" from "+out.Namespace+".", out))
			return nil
		},
	})
	return cmd
}

// enableMessage describes what enabling a namespace did.
func enableMessage(n apitypes.Namespace) string {
	switch n.Result {
	case apitypes.NamespaceJoined:
		return fmt.Sprintf("Joined %s. Members: %s.", n.Namespace, n.MembersLabel())
	case apitypes.NamespaceAlreadyMember:
		return fmt.Sprintf("You're already a member of %s.", n.Namespace)
	}
	return fmt.Sprintf("Enabled %s (%s). Its repositories can now deploy.", n.Namespace, n.Kind)
}

// membershipMessage adds what's left of a namespace after members left.
func membershipMessage(done string, c apitypes.MembershipChange) string {
	switch {
	case c.Disabled:
		return done + " It was a personal namespace, so it's disabled now."
	case c.Orphaned:
		return done + " It has no members left: it keeps deploying, but nobody here vouches for it until an owner joins."
	}
	return done
}

func escapeSegments(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// ---- projects ----

func projectCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "List, inspect, configure and delete projects"}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List projects you can read", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out []apitypes.Project
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.ProjectsPath, nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, p := range out {
				row := []string{p.Name, p.Forge + "/" + p.Repo, p.ProductionBranch, strconv.Itoa(p.Previews), p.Permission, p.URL}
				if w := p.Warning(); w != "" {
					row = append(row, w)
				}
				rows = append(rows, row)
			}
			g.table("NAME\tREPO\tBRANCH\tPREVIEWS\tACCESS\tURL", rows)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "show <project>", Short: "Show a project (by name or <host>/<owner>/<repo>)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(nil))
			if err != nil {
				return err
			}
			var p apitypes.Project
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.ProjectPath(args[0]), nil, &p); err != nil || g.JSON {
				return err
			}
			printProject(g, p)
			return nil
		},
	})
	var branch string
	set := &cobra.Command{
		Use: "set <project> --production-branch <branch>", Short: "Change project settings (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if branch == "" {
				return fmt.Errorf("nothing to set; pass --production-branch")
			}
			args, err := g.resolveArgs(cmd, args, g.projectArg(isAdmin))
			if err != nil {
				return err
			}
			var p apitypes.Project
			if err := call(cmd.Context(), g, http.MethodPatch, apitypes.ProjectPath(args[0]), apitypes.ProjectPatch{ProductionBranch: &branch}, &p); err != nil {
				return err
			}
			g.printf("%s: production branch is now %q\n", p.Name, p.ProductionBranch)
			return nil
		},
	}
	set.Flags().StringVar(&branch, "production-branch", "", "the only branch allowed to deploy production")
	cmd.AddCommand(set)
	var yes bool
	del := &cobra.Command{
		Use: "delete <project>", Short: "Delete a project, its deployments, previews and deploy tokens (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(isAdmin))
			if err != nil {
				return err
			}
			if !confirm(g, yes, fmt.Sprintf("Delete project %s and all its deployments?", args[0])) {
				return fmt.Errorf("aborted")
			}
			if err := call(cmd.Context(), g, http.MethodDelete, apitypes.ProjectPath(args[0]), nil, nil); err != nil {
				return err
			}
			g.printf("Deleted %s.\n", args[0])
			return nil
		},
	}
	del.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(del)
	return cmd
}

func printProject(g *Globals, p apitypes.Project) {
	w := g.Stdout
	fmt.Fprintf(w, "Name:               %s\n", p.Name)
	fmt.Fprintf(w, "Repository:         %s/%s\n", p.Forge, p.Repo)
	if p.Namespace != "" {
		state := ""
		if !p.NamespaceEnabled {
			state = " (⚠ not enabled: deploys are rejected)"
		}
		fmt.Fprintf(w, "Namespace:          %s%s\n", p.Namespace, state)
	}
	fmt.Fprintf(w, "URL:                %s\n", p.URL)
	fmt.Fprintf(w, "Production branch:  %s\n", p.ProductionBranch)
	if p.ActiveDeployment != nil {
		fmt.Fprintf(w, "Active deployment:  %d\n", *p.ActiveDeployment)
	} else {
		fmt.Fprintf(w, "Active deployment:  - (no production deploy yet)\n")
	}
	fmt.Fprintf(w, "Previews:           %d\n", p.Previews)
	if p.Domain != nil {
		state := "verified"
		if !p.Domain.Verified {
			state = "not verified: " + p.Domain.LastError
		}
		fmt.Fprintf(w, "Custom domain:      %s (%s)\n", p.Domain.Domain, state)
	}
	fmt.Fprintf(w, "Your access:        %s\n", p.Permission)
	fmt.Fprintf(w, "Created:            %s\n", date(p.CreatedAt))
}

// ---- previews ----

func previewCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "preview", Short: "List and delete PR previews"}
	cmd.AddCommand(&cobra.Command{
		Use: "list <project>", Short: "List a project's previews", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(nil))
			if err != nil {
				return err
			}
			var out []struct {
				Number    int64     `json:"number"`
				URL       string    `json:"url"`
				UpdatedAt time.Time `json:"updated_at"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.ProjectPath(args[0])+"/previews", nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, p := range out {
				rows = append(rows, []string{fmt.Sprintf("pr-%d", p.Number), p.URL, date(p.UpdatedAt), date(p.ExpiresAt)})
			}
			g.table("PREVIEW\tURL\tUPDATED\tEXPIRES", rows)
			return nil
		},
	})
	o := &deployOpts{}
	del := &cobra.Command{
		Use:   "delete [<project> <n>]",
		Short: "Delete a preview (with no arguments inside CI: this PR's preview, like deploy --delete)",
		Args:  cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && cienv.Detect(g.Getenv).Name != cienv.None {
				o.delete = true
				return runDeploy(cmd.Context(), g, o, ".")
			}
			args, err := g.resolveArgs(cmd, args, g.projectArg(canWrite), g.previewArg())
			if err != nil {
				return err
			}
			n, err := intArg(strings.TrimPrefix(args[1], "pr-"), "preview number")
			if err != nil {
				return err
			}
			var out struct {
				Deleted bool `json:"deleted"`
			}
			if err := call(cmd.Context(), g, http.MethodDelete, fmt.Sprintf("%s/previews/%d", apitypes.ProjectPath(args[0]), n), nil, &out); err != nil {
				return err
			}
			if out.Deleted {
				g.printf("Deleted preview pr-%d of %s.\n", n, args[0])
			} else {
				g.printf("%s has no preview pr-%d.\n", args[0], n)
			}
			return nil
		},
	}
	del.Flags().StringVar(&o.token, "token", "", "deploy token (CI mode)")
	cmd.AddCommand(del)
	return cmd
}

// ---- deployments & rollback ----

type deploymentView struct {
	ID          int64     `json:"id"`
	Environment string    `json:"environment"`
	Status      string    `json:"status"`
	CommitSHA   string    `json:"commit_sha"`
	Files       int64     `json:"files"`
	Bytes       int64     `json:"bytes"`
	CreatedAt   time.Time `json:"created_at"`
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	if sha == "" {
		return "-"
	}
	return sha
}

func deploymentCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "deployment", Short: "Inspect deployments", Aliases: []string{"deployments"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list <project>", Short: "List a project's retained deployments", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(nil))
			if err != nil {
				return err
			}
			var out []deploymentView
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.ProjectPath(args[0])+"/deployments", nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, d := range out {
				rows = append(rows, []string{
					strconv.FormatInt(d.ID, 10), d.Environment, d.Status, short(d.CommitSHA),
					strconv.FormatInt(d.Files, 10), humanBytes(d.Bytes), date(d.CreatedAt),
				})
			}
			g.table("ID\tENVIRONMENT\tSTATUS\tCOMMIT\tFILES\tSIZE\tCREATED", rows)
			return nil
		},
	})
	return cmd
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func rollbackCmd(g *Globals) *cobra.Command {
	return &cobra.Command{
		Use: "rollback <project> [<deployment-id>]", Short: "Reactivate an earlier production deployment (default: the previous one)",
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(canWrite))
			if err != nil {
				return err
			}
			body := map[string]int64{}
			if len(args) == 2 {
				id, err := intArg(args[1], "deployment id")
				if err != nil {
					return err
				}
				body["deployment_id"] = id
			}
			var out struct {
				URL        string         `json:"url"`
				Deployment deploymentView `json:"deployment"`
			}
			if err := call(cmd.Context(), g, http.MethodPost, apitypes.ProjectPath(args[0])+"/rollback", body, &out); err != nil {
				return err
			}
			g.printf("Production of %s now serves deployment %d (commit %s): %s\n", args[0], out.Deployment.ID, short(out.Deployment.CommitSHA), out.URL)
			return nil
		},
	}
}

// ---- deploy tokens ----

func tokenCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "token", Short: "Manage deploy tokens for CI systems without OIDC (repo admins)"}
	var allowProd bool
	var expires, desc string
	create := &cobra.Command{
		Use: "create <host>/<owner>/<repo>", Short: "Create a deploy token (previews only unless --allow-production)", Args: cobra.MaximumNArgs(1),
		Example: "  git pages token create github.com/acme/docs --expires 90d",
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.repoArg())
			if err != nil {
				return err
			}
			var out struct {
				ID        int64      `json:"id"`
				Repo      string     `json:"repo"`
				Token     string     `json:"token"`
				ExpiresAt *time.Time `json:"expires_at"`
			}
			body := map[string]any{"allow_production": allowProd, "expires": expires, "description": desc}
			if err := call(cmd.Context(), g, http.MethodPost, apitypes.ProjectPath(args[0])+"/tokens", body, &out); err != nil || g.JSON {
				return err
			}
			scope := "previews only"
			if allowProd {
				scope = "previews and production"
			}
			fmt.Fprintf(g.Stdout, "Deploy token %d for %s (%s, expires %s). It is shown only once:\n\n    %s\n\nUse it as FORGE_PAGES_TOKEN in CI.\n",
				out.ID, out.Repo, scope, datep(out.ExpiresAt), out.Token)
			return nil
		},
	}
	create.Flags().BoolVar(&allowProd, "allow-production", false, "also allow production deploys")
	create.Flags().StringVar(&expires, "expires", "365d", `lifetime, e.g. 90d, or "never"`)
	create.Flags().StringVar(&desc, "description", "", "note shown in token list")
	cmd.AddCommand(create)
	cmd.AddCommand(&cobra.Command{
		Use: "list <project>", Short: "List a repository's deploy tokens", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(isAdmin))
			if err != nil {
				return err
			}
			var out []struct {
				ID              int64      `json:"id"`
				AllowProduction bool       `json:"allow_production"`
				Description     string     `json:"description"`
				CreatedBy       int64      `json:"created_by"`
				CreatedAt       time.Time  `json:"created_at"`
				ExpiresAt       *time.Time `json:"expires_at"`
				LastUsedAt      *time.Time `json:"last_used_at"`
			}
			if err := call(cmd.Context(), g, http.MethodGet, apitypes.ProjectPath(args[0])+"/tokens", nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, t := range out {
				scope := "previews"
				if t.AllowProduction {
					scope = "previews+production"
				}
				rows = append(rows, []string{strconv.FormatInt(t.ID, 10), scope, date(t.CreatedAt), datep(t.ExpiresAt), datep(t.LastUsedAt), t.Description})
			}
			g.table("ID\tSCOPE\tCREATED\tEXPIRES\tLAST USED\tDESCRIPTION", rows)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "revoke <id>", Short: "Revoke a deploy token (without <id>: pick a project, then the token)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				picked, err := g.resolveArgs(cmd, nil, g.projectArg(isAdmin), g.tokenArg())
				if err != nil {
					return err
				}
				args = picked[1:]
			}
			id, err := intArg(args[0], "token id")
			if err != nil {
				return err
			}
			if err := call(cmd.Context(), g, http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", id), nil, nil); err != nil {
				return err
			}
			g.printf("Revoked deploy token %d.\n", id)
			return nil
		},
	})
	return cmd
}

// ---- domains ----

func domainCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "domain", Short: "Custom domain status and verification"}
	show := func(cmd *cobra.Command, method, path string) error {
		var out struct {
			Project string `json:"project"`
			Domain  *struct {
				Domain      string `json:"domain"`
				Verified    bool   `json:"verified"`
				LastError   string `json:"last_error"`
				CNAMETarget string `json:"cname_target"`
				TXTRecord   string `json:"txt_record"`
				TXTValue    string `json:"txt_value"`
			} `json:"domain"`
		}
		if err := call(cmd.Context(), g, method, path, nil, &out); err != nil || g.JSON {
			return err
		}
		d := out.Domain
		if d == nil {
			fmt.Fprintf(g.Stdout, "%s has no custom domain. Set `domain:` in forge-pages.yml and deploy production.\n", out.Project)
			return nil
		}
		if d.Verified {
			fmt.Fprintf(g.Stdout, "%s: %s is verified.\n", out.Project, d.Domain)
			return nil
		}
		fmt.Fprintf(g.Stdout, "%s: %s is NOT verified: %s\n\nCreate either\n  CNAME %s → %s\nor\n  TXT   %s = %q\n  plus A/AAAA records for %s pointing at this server.\n",
			out.Project, d.Domain, d.LastError, d.Domain, d.CNAMETarget, d.TXTRecord, d.TXTValue, d.Domain)
		return nil
	}
	cmd.AddCommand(&cobra.Command{
		Use: "status <project>", Short: "Show the custom domain's verification state", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(nil))
			if err != nil {
				return err
			}
			return show(cmd, http.MethodGet, apitypes.ProjectPath(args[0])+"/domain")
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "recheck <project>", Short: "Check DNS now (repo admins)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.projectArg(isAdmin))
			if err != nil {
				return err
			}
			return show(cmd, http.MethodPost, apitypes.ProjectPath(args[0])+"/domain/recheck")
		},
	})
	return cmd
}

// ---- invites & users (admins) ----

func inviteCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "invite", Short: "Create, list and revoke invites (admins)"}
	var expires string
	var admin bool
	create := &cobra.Command{
		Use: "create", Short: "Create a single-use invite code to hand over out-of-band", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out struct {
				ID        int64     `json:"id"`
				Code      string    `json:"code"`
				Role      string    `json:"role"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := call(cmd.Context(), g, http.MethodPost, "/api/v1/invites", map[string]any{"expires": expires, "admin": admin}, &out); err != nil || g.JSON {
				return err
			}
			srv, _ := g.serverURL()
			fmt.Fprintf(g.Stdout, "Invite %d (%s, expires %s). Send this to the new person:\n\n    git pages login --server %s --invite %s\n",
				out.ID, out.Role, date(out.ExpiresAt), srv, out.Code)
			return nil
		},
	}
	create.Flags().StringVar(&expires, "expires", "7d", "lifetime, e.g. 7d")
	create.Flags().BoolVar(&admin, "admin", false, "the new account becomes an admin")
	cmd.AddCommand(create)
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List invites", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out []inviteRow
			if err := call(cmd.Context(), g, http.MethodGet, "/api/v1/invites", nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, i := range out {
				rows = append(rows, []string{strconv.FormatInt(i.ID, 10), i.Role, i.Status, date(i.ExpiresAt), i.creator(), i.redeemer()})
			}
			g.table("ID\tROLE\tSTATUS\tEXPIRES\tCREATED BY\tREDEEMED BY", rows)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "revoke <id>", Short: "Revoke an invite", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.inviteArg())
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "invite id")
			if err != nil {
				return err
			}
			if err := call(cmd.Context(), g, http.MethodDelete, fmt.Sprintf("/api/v1/invites/%d", id), nil, nil); err != nil {
				return err
			}
			g.printf("Revoked invite %d.\n", id)
			return nil
		},
	})
	return cmd
}

// inviteRow is an invite as GET /api/v1/invites returns it.
type inviteRow struct {
	ID             int64     `json:"id"`
	Role           string    `json:"role"`
	Status         string    `json:"status"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedBy      *int64    `json:"created_by"`
	CreatedByName  string    `json:"created_by_name"`
	RedeemedBy     *int64    `json:"redeemed_by"`
	RedeemedByName string    `json:"redeemed_by_name"`
}

func (i inviteRow) creator() string  { return accountLabel(i.CreatedBy, i.CreatedByName) }
func (i inviteRow) redeemer() string { return accountLabel(i.RedeemedBy, i.RedeemedByName) }

// accountLabel shows an account by name; "(removed)" when it no longer exists, "-" when there's none.
func accountLabel(id *int64, name string) string {
	switch {
	case name != "":
		return name
	case id != nil:
		return "(removed)"
	}
	return "-"
}

// accountName looks up an account's name for messages, falling back to "account <id>".
func (g *Globals) accountName(cmd *cobra.Command, id int64) string {
	var us []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := g.fetch(cmd, "/api/v1/users", &us); err == nil {
		for _, u := range us {
			if u.ID == id {
				return u.Name
			}
		}
	}
	return fmt.Sprintf("account %d", id)
}

func userCmd(g *Globals) *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "Manage accounts (admins)", Aliases: []string{"users"}}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List accounts and their forge identities", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Role       string `json:"role"`
				Identities []struct {
					Forge    string `json:"forge"`
					Username string `json:"username"`
				} `json:"identities"`
				PersonalNamespaces []string `json:"personal_namespaces"`
			}
			if err := call(cmd.Context(), g, http.MethodGet, "/api/v1/users", nil, &out); err != nil || g.JSON {
				return err
			}
			var rows [][]string
			for _, u := range out {
				var ids []string
				for _, i := range u.Identities {
					ids = append(ids, i.Forge+"/"+i.Username)
				}
				rows = append(rows, []string{strconv.FormatInt(u.ID, 10), u.Name, u.Role, strings.Join(ids, ", "), strings.Join(u.PersonalNamespaces, ", ")})
			}
			g.table("ID\tNAME\tROLE\tIDENTITIES\tPERSONAL NAMESPACES", rows)
			return nil
		},
	})
	setRole := func(use, role, from, short string) *cobra.Command {
		return &cobra.Command{
			Use: use + " <id>", Short: short, Args: cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				args, err := g.resolveArgs(cmd, args, g.userArg(from))
				if err != nil {
					return err
				}
				id, err := intArg(args[0], "account id")
				if err != nil {
					return err
				}
				var acc struct {
					Name string `json:"name"`
				}
				if err := call(cmd.Context(), g, http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", id), map[string]string{"role": role}, &acc); err != nil || g.JSON {
					return err
				}
				g.printf("%s is now %s.\n", acc.Name, role)
				return nil
			},
		}
	}
	cmd.AddCommand(setRole("promote", "admin", "member", "Make an account an admin"), setRole("demote", "member", "admin", "Make an admin a regular member"))
	cmd.AddCommand(&cobra.Command{
		Use: "rename <id> <name>", Short: "Change an account's display name", Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && !g.interactive() {
				return missingArg(cmd, argPick{Name: "name"})
			}
			args, err := g.resolveArgs(cmd, args, g.userArg(""))
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "account id")
			if err != nil {
				return err
			}
			if len(args) < 2 {
				fmt.Fprintf(g.Stderr, "New name for %s: ", g.accountName(cmd, id))
				line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				args = append(args, strings.TrimSpace(line))
			}
			var acc struct {
				Name string `json:"name"`
			}
			if err := call(cmd.Context(), g, http.MethodPatch, fmt.Sprintf("/api/v1/users/%d", id), map[string]string{"name": args[1]}, &acc); err != nil || g.JSON {
				return err
			}
			g.printf("Account %d is now named %q.\n", id, acc.Name)
			return nil
		},
	})
	var yes bool
	rm := &cobra.Command{
		Use: "remove <id>", Short: "Remove an account (revokes its sessions and deploy tokens, disables its personal namespaces)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			args, err := g.resolveArgs(cmd, args, g.userArg(""))
			if err != nil {
				return err
			}
			id, err := intArg(args[0], "account id")
			if err != nil {
				return err
			}
			name := g.accountName(cmd, id)
			if !confirm(g, yes, fmt.Sprintf("Remove %s?", name)) {
				return fmt.Errorf("aborted")
			}
			if err := call(cmd.Context(), g, http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", id), nil, nil); err != nil {
				return err
			}
			g.printf("Removed %s.\n", name)
			return nil
		},
	}
	rm.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.AddCommand(rm)
	return cmd
}
