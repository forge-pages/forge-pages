package forge

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/config"
)

// Run identifies the CI run a deployment came from, as far as its forge tells.
type Run struct {
	ID      string // unique on the instance; GitLab's pipeline ID
	Number  string // counts the repository's (GitHub: the workflow's) runs; empty on GitLab
	Attempt string // counts reruns from 1; empty on GitLab
	// File is the workflow's path in the repository. Empty when unknown or in another repository.
	File string
	SHA  string // the commit File was read from
}

// Links builds the web pages of one forge. They are derived from what is stored, without asking the
// forge, so a page may no longer exist. A method returns "" when there is no page to link to; the
// zero Links, for a forge that isn't configured, always does.
type Links struct {
	web    string // base URL without a trailing slash
	routes *routes
}

// routes is what differs between forge types, below a repository's page.
type routes struct {
	commit, pull string
	branch, tag  refRoute // a branch and a tag may have the same name
	run          func(Run) string
	workflow     func(Run) string
}

// refRoute is what comes before and after the name of a branch or tag.
type refRoute struct{ before, after string }

var (
	gitHubRoutes = &routes{
		commit: "/commit/", pull: "/pull/",
		branch: refRoute{before: "/tree/refs/heads/"}, tag: refRoute{before: "/tree/refs/tags/"},
		run: func(r Run) string {
			if !isNumber(r.ID) {
				return ""
			}
			if !isNumber(r.Attempt) {
				return "/actions/runs/" + r.ID
			}
			return "/actions/runs/" + r.ID + "/attempts/" + r.Attempt
		},
		workflow: func(r Run) string { return "/actions/workflows/" + url.PathEscape(path.Base(r.File)) },
	}
	gitLabRoutes = &routes{
		commit: "/-/commit/", pull: "/-/merge_requests/",
		branch: refRoute{"/-/tree/", "?ref_type=heads"}, tag: refRoute{"/-/tree/", "?ref_type=tags"},
		run: func(r Run) string { return numbered("/-/pipelines/", r.ID) },
		workflow: func(r Run) string {
			file := escapePath(r.File)
			if file == "" || !commitRe.MatchString(r.SHA) {
				return ""
			}
			return "/-/blob/" + r.SHA + "/" + file
		},
	}
	// Forgejo addresses a run by its number in the repository, Gitea by its ID on the instance.
	forgejoRoutes = giteaLike(func(r Run) string { return numbered("/actions/runs/", r.Number) })
	giteaRoutes   = giteaLike(func(r Run) string { return numbered("/actions/runs/", r.ID) })
)

func giteaLike(run func(Run) string) *routes {
	return &routes{
		commit: "/commit/", pull: "/pulls/",
		branch: refRoute{before: "/src/branch/"}, tag: refRoute{before: "/src/tag/"},
		run:      run,
		workflow: func(r Run) string { return "/actions?workflow=" + url.QueryEscape(path.Base(r.File)) },
	}
}

var (
	commitRe  = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)
	numberRe  = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	pullRefRe = regexp.MustCompile(`^refs/(?:pull/([0-9]+)/(?:head|merge)|merge-requests/([0-9]+)/(?:head|merge|train))$`)
)

// maxRef is longer than any ref a forge accepts.
const maxRef = 1024

func isNumber(s string) bool { return numberRe.MatchString(s) }

func numbered(prefix, n string) string {
	if !isNumber(n) {
		return ""
	}
	return prefix + n
}

// escapePath escapes a path's segments and keeps its slashes. A path with empty or dot segments,
// which would lead somewhere else, is "".
func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		if s == "" || s == "." || s == ".." {
			return ""
		}
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

func (l Links) page(p string) string {
	p = escapePath(p)
	if p == "" || !strings.HasPrefix(l.web, "https://") && !strings.HasPrefix(l.web, "http://") {
		return ""
	}
	return l.web + "/" + p
}

// below is a page of a repository; an empty suffix means that there is none.
func (l Links) below(repo, suffix string) string {
	base := l.page(repo)
	if base == "" || suffix == "" {
		return ""
	}
	return base + suffix
}

// Repo is a repository's page.
func (l Links) Repo(repo string) string { return l.page(repo) }

// Owner is the page of a user, organization or group.
func (l Links) Owner(path string) string { return l.page(path) }

// User is the page of a user who started a CI run. Apps ("dependabot[bot]") have none.
func (l Links) User(name string) string {
	if strings.HasSuffix(name, "[bot]") || strings.Contains(name, "/") {
		return ""
	}
	return l.page(name)
}

// Commit is a commit's page. sha comes from whoever deployed, so it may be anything.
func (l Links) Commit(repo, sha string) string {
	if l.routes == nil || !commitRe.MatchString(sha) {
		return ""
	}
	return l.below(repo, l.routes.commit+sha)
}

// Branch is the page of a branch given by its short name.
func (l Links) Branch(repo, name string) string {
	name = escapePath(name)
	if l.routes == nil || name == "" {
		return ""
	}
	return l.below(repo, l.routes.branch.before+name+l.routes.branch.after)
}

// Ref is the page of a full ref: a branch, a tag or the pull request it belongs to. A short name
// is ambiguous and has none. ref comes from whoever deployed, so it may be anything.
func (l Links) Ref(repo, ref string) string {
	if len(ref) > maxRef {
		return ""
	}
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return l.Branch(repo, name)
	}
	if name, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		name = escapePath(name)
		if l.routes == nil || name == "" {
			return ""
		}
		return l.below(repo, l.routes.tag.before+name+l.routes.tag.after)
	}
	if m := pullRefRe.FindStringSubmatch(ref); m != nil {
		return l.Pull(repo, m[1]+m[2])
	}
	return ""
}

// Pull is the page of a pull or merge request.
func (l Links) Pull(repo, number string) string {
	if l.routes == nil {
		return ""
	}
	return l.below(repo, numbered(l.routes.pull, number))
}

// Run is the page of a CI run.
func (l Links) Run(repo string, r Run) string {
	if l.routes == nil {
		return ""
	}
	return l.below(repo, l.routes.run(r))
}

// Workflow is the page of the workflow a CI run belongs to: its runs, or on GitLab its file.
func (l Links) Workflow(repo string, r Run) string {
	if l.routes == nil || escapePath(r.File) == "" {
		return ""
	}
	return l.below(repo, l.routes.workflow(r))
}

func (g *github) Links() Links { return Links{g.cfg.URL, gitHubRoutes} }
func (g *gitlab) Links() Links { return Links{g.cfg.URL, gitLabRoutes} }

func (f *forgejo) Links() Links {
	if f.cfg.Type == config.ForgeGitea {
		return Links{f.cfg.URL, giteaRoutes}
	}
	return Links{f.cfg.URL, forgejoRoutes}
}

// Links returns the link builder of the forge with this host; without one it links nowhere.
func (r Registry) Links(host string) Links {
	if f, ok := r[host]; ok {
		return f.Links()
	}
	return Links{}
}
