// Package cienv detects the CI system from environment variables, obtains its CI identity token,
// and writes CI outputs (spec 6.2).
package cienv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/fpenv"
)

// CI systems.
const (
	GitHub     = "github"
	Forgejo    = "forgejo" // also Gitea Actions
	GitLab     = "gitlab"
	Woodpecker = "woodpecker"
	Generic    = "generic"
	None       = ""
)

// Env is the detected CI context.
type Env struct {
	Name     string
	Repo     string // owner/repo as the CI reports it (display only; the server trusts the token)
	SHA      string
	Ref      string
	PRNumber int // set for PR/MR pipelines

	getenv func(string) string
}

var prRef = regexp.MustCompile(`^refs/pull/(\d+)/`)

// Detect inspects the environment.
func Detect(getenv func(string) string) Env {
	e := Env{getenv: getenv}
	getenv = e.Getenv
	switch {
	case getenv("FORGEJO_ACTIONS") != "" || getenv("GITEA_ACTIONS") != "":
		e.Name = Forgejo
		e.fromActions()
	case getenv("GITHUB_ACTIONS") == "true":
		e.Name = GitHub
		e.fromActions()
	case getenv("GITLAB_CI") != "":
		e.Name = GitLab
		e.Repo, e.SHA, e.Ref = getenv("CI_PROJECT_PATH"), getenv("CI_COMMIT_SHA"), getenv("CI_COMMIT_REF_NAME")
		if getenv("CI_PIPELINE_SOURCE") == "merge_request_event" {
			e.PRNumber, _ = strconv.Atoi(getenv("CI_MERGE_REQUEST_IID"))
		}
	case getenv("CI_SYSTEM_NAME") == "woodpecker" || getenv("CI") == "woodpecker":
		e.Name = Woodpecker
		e.Repo, e.SHA, e.Ref = getenv("CI_REPO"), getenv("CI_COMMIT_SHA"), getenv("CI_COMMIT_REF")
		if getenv("CI_PIPELINE_EVENT") == "pull_request" {
			e.PRNumber, _ = strconv.Atoi(getenv("CI_COMMIT_PULL_REQUEST"))
		}
	case getenv("CI") != "":
		e.Name = Generic
	}
	return e
}

func (e *Env) fromActions() {
	g := e.Getenv
	e.Repo, e.SHA, e.Ref = g("GITHUB_REPOSITORY"), g("GITHUB_SHA"), g("GITHUB_REF")
	ev := g("GITHUB_EVENT_NAME")
	if ev != "pull_request" && ev != "pull_request_target" {
		return
	}
	if m := prRef.FindStringSubmatch(e.Ref); m != nil {
		e.PRNumber, _ = strconv.Atoi(m[1])
	}
	// Prefer the PR head commit over the merge commit for display.
	if p := g("GITHUB_EVENT_PATH"); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			var ev struct {
				Number      int `json:"number"`
				PullRequest struct {
					Number int `json:"number"`
					Head   struct {
						SHA string `json:"sha"`
					} `json:"head"`
				} `json:"pull_request"`
			}
			if json.Unmarshal(raw, &ev) == nil {
				if ev.PullRequest.Head.SHA != "" {
					e.SHA = ev.PullRequest.Head.SHA
				}
				if e.PRNumber == 0 {
					e.PRNumber = max(ev.PullRequest.Number, ev.Number)
				}
			}
		}
	}
}

// Getenv reads a variable from the environment the Env was detected from.
func (e Env) Getenv(k string) string {
	return fpenv.Getenv(e.getenv, k)
}

// IsActions reports whether this is GitHub or Forgejo/Gitea Actions.
func (e Env) IsActions() bool { return e.Name == GitHub || e.Name == Forgejo }

// idTokenTimeout bounds the request for an Actions identity token.
const idTokenTimeout = 30 * time.Second

// IDToken returns a CI identity token for the audience: FORGE_PAGES_ID_TOKEN if set, otherwise
// requested from the Actions runtime (GitHub, Forgejo ≥ 15).
func (e Env) IDToken(ctx context.Context, audience string) (string, error) {
	if t := strings.TrimSpace(e.Getenv("FORGE_PAGES_ID_TOKEN")); t != "" {
		return t, nil
	}
	reqURL, reqTok := e.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"), e.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if reqURL == "" || reqTok == "" {
		switch e.Name {
		case GitHub:
			return "", errors.New("no CI identity token available: add `permissions: id-token: write` to the workflow (fork PRs never get one)")
		case Forgejo:
			return "", errors.New("no CI identity token available: set `enable-openid-connect: true` (Forgejo ≥ 15) or `permissions: id-token: write` (Gitea), or use a project token")
		case GitLab:
			return "", errors.New("no CI identity token: declare it with `id_tokens: FORGE_PAGES_ID_TOKEN: aud: <server URL>`")
		}
		return "", errors.New("no credentials: set FORGE_PAGES_TOKEN (project token) or FORGE_PAGES_ID_TOKEN")
	}
	u, err := url.Parse(reqURL)
	if err != nil {
		return "", fmt.Errorf("ACTIONS_ID_TOKEN_REQUEST_URL: %w", err)
	}
	q := u.Query()
	q.Set("audience", audience)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+reqTok)
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: idTokenTimeout}).Do(req)
	if err != nil {
		return "", fmt.Errorf("requesting CI identity token: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("requesting CI identity token: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var r struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Value == "" {
		return "", errors.New("requesting CI identity token: unexpected response")
	}
	return r.Value, nil
}

// Outputs are the values written for later CI steps.
type Outputs struct {
	URL         string
	Project     string
	Environment string
	// Access is the environment's effective access mode after the deploy (public, private or
	// password); empty from servers without protection.
	Access   string
	Deleted  bool
	Warnings []string
}

// dotenvFile is the GitLab dotenv report written for later jobs (FORGE_PAGES_URL, …).
const dotenvFile = "forge-pages.env"

// WriteOutputs writes $GITHUB_OUTPUT and the job summary (Actions) or forge-pages.env (GitLab dotenv).
func (e Env) WriteOutputs(o Outputs) error {
	switch {
	case e.IsActions():
		if p := e.Getenv("GITHUB_OUTPUT"); p != "" {
			if err := appendFile(p, fmt.Sprintf("url=%s\nproject=%s\nenvironment=%s\naccess=%s\n", o.URL, o.Project, o.Environment, o.Access)); err != nil {
				return err
			}
		}
		if p := e.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
			return appendFile(p, summary(o))
		}
	case e.Name == GitLab:
		return writeDotenv(dotenvFile, o)
	}
	return nil
}

func writeDotenv(path string, o Outputs) error {
	body := fmt.Sprintf("FORGE_PAGES_URL=%s\nFORGE_PAGES_PROJECT=%s\nFORGE_PAGES_ENVIRONMENT=%s\nFORGE_PAGES_ACCESS=%s\n", o.URL, o.Project, o.Environment, o.Access)
	return os.WriteFile(path, []byte(body), 0o600)
}

func summary(o Outputs) string {
	var b strings.Builder
	if o.Deleted {
		fmt.Fprintf(&b, "### forge-pages\n\nPreview `%s` of `%s` was removed.\n", o.Environment, o.Project)
		return b.String()
	}
	fmt.Fprintf(&b, "### forge-pages\n\n| | |\n|---|---|\n| Project | `%s` |\n| Environment | `%s` |\n| URL | %s |\n", o.Project, o.Environment, o.URL)
	if o.Access != "" {
		fmt.Fprintf(&b, "| Access | %s |\n", AccessLabel(o.Access))
	}
	for _, w := range o.Warnings {
		fmt.Fprintf(&b, "\n> [!NOTE]\n> %s\n", w)
	}
	return b.String()
}

func appendFile(path, s string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(s); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// AccessLabel describes an effective access mode for CI summaries and comments. It never includes a
// password or a credential.
func AccessLabel(mode string) string {
	switch mode {
	case "private":
		return "🔒 private: sign in with the forge, repository read access required"
	case "password":
		return "🔑 password protected: ask the maintainers for the password"
	case "public":
		return "public"
	}
	return mode
}
