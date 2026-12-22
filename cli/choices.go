package cli

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/format"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// The argument pickers below fetch candidates for a missing positional argument. Fetching never
// prints, even with --json.

// projectArg picks a project by name. keep filters the candidates (nil: all readable projects).
func projectArg(keep func(apitypes.Project) bool) argPick {
	return argPick{
		Name: "project",
		Hint: "List projects with: git pages project list",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			ps, err := projectsWhere(cmd, c, keep)
			var out []Choice
			for _, p := range ps {
				out = append(out, Choice{Value: p.Name, Label: fmt.Sprintf("%s  (%s)", p.RepoRef(), p.Permission)})
			}
			return out, err
		},
	}
}

func projectsWhere(cmd *cobra.Command, c *api.Client, keep func(apitypes.Project) bool) ([]apitypes.Project, error) {
	ps, err := c.Projects(cmd.Context(), api.ListOptions{})
	if err != nil || keep == nil {
		return ps.Items, err
	}
	var out []apitypes.Project
	for _, p := range ps.Items {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// repoArg picks a repository (<host>/<owner>/<repo>) among the projects you administer.
func repoArg() argPick {
	return argPick{
		Name: "repository",
		Hint: "Pass <host>/<owner>/<repo>, e.g. github.com/acme/docs (the repository needs no project yet)",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			ps, err := projectsWhere(cmd, c, apitypes.Project.IsAdmin)
			var out []Choice
			for _, p := range ps {
				out = append(out, Choice{Value: p.RepoRef(), Label: p.Name})
			}
			return out, err
		},
	}
}

// previewArg picks a preview number of the project in prev[0].
func previewArg() argPick {
	return argPick{
		Name: "preview",
		Hint: "List previews with: git pages preview list <project>",
		Choices: func(cmd *cobra.Command, c *api.Client, prev []string) ([]Choice, error) {
			ps, err := c.Previews(cmd.Context(), prev[0], api.ListOptions{})
			var out []Choice
			for _, p := range ps.Items {
				out = append(out, Choice{
					Value: strconv.FormatInt(p.Number, 10),
					Label: fmt.Sprintf("%s  %s  updated %s", format.PreviewName(p.Number), p.URL, format.Date(p.UpdatedAt)),
				})
			}
			return out, err
		},
	}
}

// deploymentArg picks a retained deployment of the project in prev[0].
func deploymentArg() argPick {
	return argPick{
		Name: "deployment",
		Hint: "List deployments with: git pages deployment list <project>",
		Choices: func(cmd *cobra.Command, c *api.Client, prev []string) ([]Choice, error) {
			ds, err := c.Deployments(cmd.Context(), prev[0], api.ListOptions{})
			var out []Choice
			for _, d := range ds.Items {
				out = append(out, Choice{
					Value: strconv.FormatInt(d.ID, 10),
					Label: fmt.Sprintf("%s  %s  %s  %s", d.Environment, d.Status, cmp.Or(format.ShortSHA(d.CommitSHA), "-"), format.Date(d.CreatedAt)),
				})
			}
			return out, err
		},
	}
}

// sessionArg picks one of your sessions.
func sessionArg() argPick {
	return argPick{
		Name: "session",
		Hint: "List sessions with: git pages session list",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			ss, err := c.Sessions(cmd.Context(), api.ListOptions{})
			var out []Choice
			for _, s := range ss.Items {
				label := s.Client + ", last used " + format.Date(s.LastUsedAt)
				if s.Current {
					label += " (this session)"
				}
				out = append(out, Choice{Value: s.Id, Label: label})
			}
			return out, err
		},
	}
}

// tokenArg picks a project token id of the project in prev[0].
func tokenArg() argPick {
	return argPick{
		Name: "token",
		Hint: "List tokens with: git pages token list <project>",
		Choices: func(cmd *cobra.Command, c *api.Client, prev []string) ([]Choice, error) {
			ts, err := c.Tokens(cmd.Context(), prev[0], api.ListOptions{})
			var out []Choice
			for _, t := range ts.Items {
				label := fmt.Sprintf("%s, expires %s, last used %s", format.TokenScopes(t), format.DateP(t.ExpiresAt), format.DateP(t.LastUsedAt))
				if t.Description != "" {
					label = t.Description + "  " + label
				}
				out = append(out, Choice{Value: strconv.FormatInt(t.ID, 10), Label: label})
			}
			return out, err
		},
	}
}

// namespaceArg picks an enabled namespace.
func namespaceArg() argPick {
	return argPick{
		Name: "namespace",
		Hint: "List namespaces with: git pages namespace list",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			ns, err := c.Namespaces(cmd.Context(), api.ListOptions{})
			var out []Choice
			for _, n := range ns.Items {
				out = append(out, Choice{Value: n.Namespace, Label: n.Kind + ", " + format.Members(n)})
			}
			return out, err
		},
	}
}

// memberArg picks a member identity of the namespace in prev[0].
func memberArg() argPick {
	return argPick{
		Name: "member",
		Hint: "Pass the member identity as <forge host>/<username>; list members with: git pages namespace list",
		Choices: func(cmd *cobra.Command, c *api.Client, prev []string) ([]Choice, error) {
			members, err := c.Members(cmd.Context(), strings.Trim(prev[0], "/"), api.ListOptions{})
			var out []Choice
			for _, m := range members.Items {
				label := m.AccountName
				if f := format.MemberFlag(m); f != "" {
					label += "  " + f
				}
				out = append(out, Choice{Value: m.Identity, Label: label})
			}
			return out, err
		},
	}
}

// inviteArg picks an open invite.
func inviteArg() argPick {
	return argPick{
		Name: "invite",
		Hint: "List invites with: git pages invite list",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			is, err := c.Invites(cmd.Context(), api.ListOptions{})
			var out []Choice
			for _, i := range is.Items {
				if i.Status == apitypes.InviteOpen {
					out = append(out, Choice{Value: strconv.FormatInt(i.ID, 10), Label: fmt.Sprintf("%s, expires %s", i.Role, format.Date(i.ExpiresAt))})
				}
			}
			return out, err
		},
	}
}

// userArg picks an account; role filters by current role ("" for all).
func userArg(role string) argPick {
	return argPick{
		Name: "account",
		Hint: "List accounts with: git pages user list",
		Choices: func(cmd *cobra.Command, c *api.Client, _ []string) ([]Choice, error) {
			us, err := c.Users(cmd.Context(), api.ListOptions{})
			var out []Choice
			for _, u := range us.Items {
				if role == "" || u.Role == role {
					out = append(out, Choice{Value: strconv.FormatInt(u.ID, 10), Label: fmt.Sprintf("%s (%s)  %s", u.Name, u.Role, format.Identities(u.Identities))})
				}
			}
			return out, err
		},
	}
}

// identityArg picks one of your own identities from me.
func identityArg(me apitypes.Me) argPick {
	return argPick{
		Name: "identity",
		Hint: "List yours with: git pages whoami",
		Choices: func(*cobra.Command, *api.Client, []string) ([]Choice, error) {
			var out []Choice
			for _, i := range me.Identities {
				out = append(out, Choice{Value: i.Ref(), Label: "id " + i.UserID})
			}
			return out, nil
		},
	}
}

// intArg parses a positive number argument.
func intArg(s, what string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive number, got %q", what, s)
	}
	return n, nil
}

// accountName looks up an account's name for messages, falling back to "account <id>".
func accountName(cmd *cobra.Command, c *api.Client, id int64) string {
	us, _ := c.Users(cmd.Context(), api.ListOptions{})
	for _, u := range us.Items {
		if u.ID == id {
			return cmp.Or(u.Name, fmt.Sprintf("account %d", id))
		}
	}
	return fmt.Sprintf("account %d", id)
}
