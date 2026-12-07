package cli

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/internal/apitypes"
)

// fetch GETs a list for a picker (never printed, even with --json).
func (g *Globals) fetch(cmd *cobra.Command, path string, out any) error {
	c, err := g.client(true)
	if err != nil {
		return err
	}
	return c.Do(cmd.Context(), http.MethodGet, path, nil, out)
}

// projectArg picks a project by name. keep filters the candidates (nil: all readable projects).
func (g *Globals) projectArg(keep func(apitypes.Project) bool) argPick {
	return argPick{
		Name: "project",
		Hint: "List projects with: git pages project list",
		Choices: func(cmd *cobra.Command, _ []string) ([]Choice, error) {
			var ps []apitypes.Project
			if err := g.fetch(cmd, apitypes.ProjectsPath, &ps); err != nil {
				return nil, err
			}
			var out []Choice
			for _, p := range ps {
				if keep == nil || keep(p) {
					out = append(out, Choice{Value: p.Name, Label: fmt.Sprintf("%s/%s  (%s)", p.Forge, p.Repo, p.Permission)})
				}
			}
			return out, nil
		},
	}
}

func canWrite(p apitypes.Project) bool { return p.Permission == "write" || p.Permission == "admin" }
func isAdmin(p apitypes.Project) bool  { return p.Permission == "admin" }

// repoArg picks a repository (<host>/<owner>/<repo>) among existing projects.
func (g *Globals) repoArg() argPick {
	pick := g.projectArg(isAdmin)
	pick.Name = "repository"
	pick.Hint = "Pass <host>/<owner>/<repo>, e.g. github.com/acme/docs (the repository needs no project yet)"
	inner := pick.Choices
	pick.Choices = func(cmd *cobra.Command, prev []string) ([]Choice, error) {
		cs, err := inner(cmd, prev)
		for i := range cs {
			repo, _, _ := strings.Cut(cs[i].Label, "  ")
			cs[i] = Choice{Value: repo, Label: cs[i].Value}
		}
		return cs, err
	}
	return pick
}

// previewArg picks a preview number of the project in prev[0].
func (g *Globals) previewArg() argPick {
	return argPick{
		Name: "preview",
		Hint: "List previews with: git pages preview list <project>",
		Choices: func(cmd *cobra.Command, prev []string) ([]Choice, error) {
			var ps []struct {
				Number    int64     `json:"number"`
				URL       string    `json:"url"`
				UpdatedAt time.Time `json:"updated_at"`
			}
			if err := g.fetch(cmd, apitypes.ProjectPath(prev[0])+"/previews", &ps); err != nil {
				return nil, err
			}
			var out []Choice
			for _, p := range ps {
				out = append(out, Choice{Value: strconv.FormatInt(p.Number, 10), Label: fmt.Sprintf("pr-%d  %s  updated %s", p.Number, p.URL, date(p.UpdatedAt))})
			}
			return out, nil
		},
	}
}

// tokenArg picks a deploy token id of the project in prev[0].
func (g *Globals) tokenArg() argPick {
	return argPick{
		Name: "token",
		Hint: "List tokens with: git pages token list <project>",
		Choices: func(cmd *cobra.Command, prev []string) ([]Choice, error) {
			var ts []struct {
				ID              int64      `json:"id"`
				AllowProduction bool       `json:"allow_production"`
				Description     string     `json:"description"`
				ExpiresAt       *time.Time `json:"expires_at"`
				LastUsedAt      *time.Time `json:"last_used_at"`
			}
			if err := g.fetch(cmd, apitypes.ProjectPath(prev[0])+"/tokens", &ts); err != nil {
				return nil, err
			}
			var out []Choice
			for _, t := range ts {
				scope := "previews"
				if t.AllowProduction {
					scope = "previews+production"
				}
				label := fmt.Sprintf("%s, expires %s, last used %s", scope, datep(t.ExpiresAt), datep(t.LastUsedAt))
				if t.Description != "" {
					label = t.Description + "  " + label
				}
				out = append(out, Choice{Value: strconv.FormatInt(t.ID, 10), Label: label})
			}
			return out, nil
		},
	}
}

// namespaceArg picks an enabled namespace.
func (g *Globals) namespaceArg() argPick {
	return argPick{
		Name: "namespace",
		Hint: "List namespaces with: git pages namespace list",
		Choices: func(cmd *cobra.Command, _ []string) ([]Choice, error) {
			var ns []apitypes.Namespace
			if err := g.fetch(cmd, apitypes.NamespacesPath, &ns); err != nil {
				return nil, err
			}
			var out []Choice
			for _, n := range ns {
				out = append(out, Choice{Value: n.Namespace, Label: n.Kind + ", " + n.MembersLabel()})
			}
			return out, nil
		},
	}
}

// memberArg picks a member identity of the namespace in args[0].
func (g *Globals) memberArg() argPick {
	return argPick{
		Name: "member",
		Hint: "Pass the member identity as <forge host>/<username>; list members with: git pages namespace list",
		Choices: func(cmd *cobra.Command, args []string) ([]Choice, error) {
			var ns []apitypes.Namespace
			if err := g.fetch(cmd, apitypes.NamespacesPath, &ns); err != nil {
				return nil, err
			}
			var out []Choice
			for _, n := range ns {
				if len(args) == 0 || !strings.EqualFold(n.Namespace, strings.Trim(args[0], "/")) {
					continue
				}
				for _, m := range n.Members {
					label := m.AccountName
					if f := m.Flag(); f != "" {
						label += "  " + f
					}
					out = append(out, Choice{Value: m.Identity, Label: label})
				}
			}
			return out, nil
		},
	}
}

// inviteArg picks an open invite.
func (g *Globals) inviteArg() argPick {
	return argPick{
		Name: "invite",
		Hint: "List invites with: git pages invite list",
		Choices: func(cmd *cobra.Command, _ []string) ([]Choice, error) {
			var is []struct {
				ID        int64     `json:"id"`
				Role      string    `json:"role"`
				Status    string    `json:"status"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := g.fetch(cmd, "/api/v1/invites", &is); err != nil {
				return nil, err
			}
			var out []Choice
			for _, i := range is {
				if i.Status == "open" {
					out = append(out, Choice{Value: strconv.FormatInt(i.ID, 10), Label: fmt.Sprintf("%s, expires %s", i.Role, date(i.ExpiresAt))})
				}
			}
			return out, nil
		},
	}
}

// userArg picks an account; role filters by current role ("" for all).
func (g *Globals) userArg(role string) argPick {
	return argPick{
		Name: "account",
		Hint: "List accounts with: git pages user list",
		Choices: func(cmd *cobra.Command, _ []string) ([]Choice, error) {
			var us []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Role       string `json:"role"`
				Identities []struct {
					Forge    string `json:"forge"`
					Username string `json:"username"`
				} `json:"identities"`
			}
			if err := g.fetch(cmd, "/api/v1/users", &us); err != nil {
				return nil, err
			}
			var out []Choice
			for _, u := range us {
				if role != "" && u.Role != role {
					continue
				}
				var ids []string
				for _, i := range u.Identities {
					ids = append(ids, i.Forge+"/"+i.Username)
				}
				out = append(out, Choice{Value: strconv.FormatInt(u.ID, 10), Label: fmt.Sprintf("%s (%s)  %s", u.Name, u.Role, strings.Join(ids, ", "))})
			}
			return out, nil
		},
	}
}
