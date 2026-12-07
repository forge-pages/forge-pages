// Package comment upserts the sticky preview comment on a PR/MR using the CI job's own forge token
// (spec 7.1, ADR-0006). Failures are reported to the caller as warnings, never as deploy failures.
package comment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/cli/internal/cienv"
)

// Marker identifies forge-pages' own comment.
const (
	Marker       = "<!-- forge-pages:preview -->"
	legacyMarker = "<!-- git-pages:preview -->"
)

func isPreviewComment(body string) bool {
	return strings.Contains(body, Marker) || strings.Contains(body, legacyMarker)
}

// Info is what the comment shows.
type Info struct {
	URL         string
	Project     string
	Environment string
	SHA         string
	Time        time.Time
	Notes       []string
	Deleted     bool
}

// Body renders the comment.
func Body(i Info) string {
	var b strings.Builder
	b.WriteString(Marker + "\n")
	if i.Deleted {
		fmt.Fprintf(&b, "**forge-pages:** the preview `%s` of `%s` was removed.\n", i.Environment, i.Project)
		return b.String()
	}
	fmt.Fprintf(&b, "**forge-pages preview:** %s\n\n", i.URL)
	b.WriteString("| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Project | `%s` |\n", i.Project)
	if i.SHA != "" {
		sha := i.SHA
		if len(sha) > 12 {
			sha = sha[:12]
		}
		fmt.Fprintf(&b, "| Commit | `%s` |\n", sha)
	}
	fmt.Fprintf(&b, "| Deployed | %s |\n", i.Time.UTC().Format("2006-01-02 15:04 UTC"))
	for _, n := range i.Notes {
		fmt.Fprintf(&b, "\n> %s\n", n)
	}
	return b.String()
}

// ErrNoToken means no forge token is available for commenting.
var ErrNoToken = errors.New("no forge token available for the preview comment")

// Upsert creates or updates the sticky comment for the PR/MR in env.
func Upsert(ctx context.Context, env cienv.Env, client *http.Client, body string) error {
	if env.PRNumber <= 0 {
		return errors.New("not a pull/merge request pipeline")
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	switch {
	case env.IsActions():
		tok := firstNonEmpty(env.Getenv("FORGE_PAGES_FORGE_TOKEN"), env.Getenv("GITHUB_TOKEN"), env.Getenv("GITEA_TOKEN"))
		if tok == "" {
			return ErrNoToken
		}
		api := strings.TrimSuffix(firstNonEmpty(env.Getenv("GITHUB_API_URL"), "https://api.github.com"), "/")
		c := &issueComments{client: client, token: tok, base: fmt.Sprintf("%s/repos/%s/issues", api, env.Repo), number: env.PRNumber}
		return c.upsert(ctx, body)
	case env.Name == cienv.GitLab:
		tok := firstNonEmpty(env.Getenv("FORGE_PAGES_GITLAB_TOKEN"), env.Getenv("FORGE_PAGES_FORGE_TOKEN"))
		if tok == "" {
			return ErrNoToken
		}
		api := strings.TrimSuffix(env.Getenv("CI_API_V4_URL"), "/")
		c := &gitlabNotes{client: client, token: tok, base: fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", api, url.PathEscape(env.Getenv("CI_PROJECT_ID")), env.PRNumber)}
		return c.upsert(ctx, body)
	}
	return fmt.Errorf("preview comments are not supported on %s CI", firstNonEmpty(env.Name, "this"))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

type httpDoer struct {
	client *http.Client
	auth   func(*http.Request)
}

func (h httpDoer) do(ctx context.Context, method, u string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	h.auth(req)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s %s: HTTP %d: %s", method, u, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// issueComments implements GitHub and Forgejo/Gitea (same REST shape).
type issueComments struct {
	client *http.Client
	token  string
	base   string // …/repos/{owner}/{repo}/issues
	number int
}

func (c *issueComments) upsert(ctx context.Context, body string) error {
	h := httpDoer{c.client, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+c.token) }}
	for page := 1; page <= 20; page++ {
		var list []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		if err := h.do(ctx, http.MethodGet, fmt.Sprintf("%s/%d/comments?per_page=100&limit=50&page=%d", c.base, c.number, page), nil, &list); err != nil {
			return err
		}
		for _, cm := range list {
			if isPreviewComment(cm.Body) {
				return h.do(ctx, http.MethodPatch, fmt.Sprintf("%s/comments/%d", c.base, cm.ID), map[string]string{"body": body}, nil)
			}
		}
		if len(list) < 50 {
			break
		}
	}
	return h.do(ctx, http.MethodPost, fmt.Sprintf("%s/%d/comments", c.base, c.number), map[string]string{"body": body}, nil)
}

// gitlabNotes implements GitLab merge request notes.
type gitlabNotes struct {
	client *http.Client
	token  string
	base   string // …/projects/{id}/merge_requests/{iid}/notes
}

func (c *gitlabNotes) upsert(ctx context.Context, body string) error {
	h := httpDoer{c.client, func(r *http.Request) { r.Header.Set("PRIVATE-TOKEN", c.token) }}
	for page := 1; page <= 20; page++ {
		var list []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		if err := h.do(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d&sort=asc", c.base, page), nil, &list); err != nil {
			return err
		}
		for _, n := range list {
			if isPreviewComment(n.Body) {
				return h.do(ctx, http.MethodPut, fmt.Sprintf("%s/%d", c.base, n.ID), map[string]string{"body": body}, nil)
			}
		}
		if len(list) < 100 {
			break
		}
	}
	return h.do(ctx, http.MethodPost, c.base, map[string]string{"body": body}, nil)
}
