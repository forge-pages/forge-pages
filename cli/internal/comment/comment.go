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
	"github.com/forge-pages/forge-pages/cli/internal/format"
)

// Marker identifies forge-pages' own comment.
const Marker = "<!-- forge-pages:preview -->"

func isPreviewComment(body string) bool { return strings.Contains(body, Marker) }

const (
	// timeout bounds each request to the forge.
	timeout = 30 * time.Second
	// maxPages bounds the search for an existing comment: a PR with more comments than this many
	// pages gets a new one.
	maxPages = 20
	// perPage is the page size asked of GitHub (per_page) and GitLab; GitHub and GitLab allow up
	// to 100.
	perPage = 100
	// forgejoPerPage is the page size asked of Forgejo/Gitea (limit), whose default maximum is 50.
	// The GitHub-shaped request sends both, so a page from either forge is full at this size.
	forgejoPerPage = 50
)

// Info is what the comment shows.
type Info struct {
	URL         string
	Project     string
	Environment string
	Access      string // effective access mode; empty from servers without protection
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
	if i.Access != "" {
		fmt.Fprintf(&b, "| Access | %s |\n", cienv.AccessLabel(i.Access))
	}
	if i.SHA != "" {
		fmt.Fprintf(&b, "| Commit | `%s` |\n", format.ShortSHA(i.SHA))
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
func Upsert(ctx context.Context, env cienv.Env, body string) error {
	if env.PRNumber <= 0 {
		return errors.New("not a pull/merge request pipeline")
	}
	client := &http.Client{Timeout: timeout}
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

// thread is a PR/MR's comment list on one forge API.
type thread struct {
	h        httpDoer
	listURL  func(page int) string
	fullPage int // a page this long may have a next one
	// updateURL is where an existing comment is updated with updateMethod.
	updateURL    func(id int64) string
	updateMethod string
	createURL    string
}

// upsert updates the first comment carrying Marker, or creates one.
func (t thread) upsert(ctx context.Context, body string) error {
	in := map[string]string{"body": body}
	for page := 1; page <= maxPages; page++ {
		var list []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		if err := t.h.do(ctx, http.MethodGet, t.listURL(page), nil, &list); err != nil {
			return err
		}
		for _, c := range list {
			if isPreviewComment(c.Body) {
				return t.h.do(ctx, t.updateMethod, t.updateURL(c.ID), in, nil)
			}
		}
		if len(list) < t.fullPage {
			break
		}
	}
	return t.h.do(ctx, http.MethodPost, t.createURL, in, nil)
}

// issueComments implements GitHub and Forgejo/Gitea (same REST shape).
type issueComments struct {
	client *http.Client
	token  string
	base   string // …/repos/{owner}/{repo}/issues
	number int
}

func (c *issueComments) upsert(ctx context.Context, body string) error {
	return thread{
		h: httpDoer{c.client, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+c.token) }},
		listURL: func(page int) string {
			return fmt.Sprintf("%s/%d/comments?per_page=%d&limit=%d&page=%d", c.base, c.number, perPage, forgejoPerPage, page)
		},
		fullPage:     forgejoPerPage,
		updateURL:    func(id int64) string { return fmt.Sprintf("%s/comments/%d", c.base, id) },
		updateMethod: http.MethodPatch,
		createURL:    fmt.Sprintf("%s/%d/comments", c.base, c.number),
	}.upsert(ctx, body)
}

// gitlabNotes implements GitLab merge request notes.
type gitlabNotes struct {
	client *http.Client
	token  string
	base   string // …/projects/{id}/merge_requests/{iid}/notes
}

func (c *gitlabNotes) upsert(ctx context.Context, body string) error {
	return thread{
		h:            httpDoer{c.client, func(r *http.Request) { r.Header.Set("PRIVATE-TOKEN", c.token) }},
		listURL:      func(page int) string { return fmt.Sprintf("%s?per_page=%d&page=%d&sort=asc", c.base, perPage, page) },
		fullPage:     perPage,
		updateURL:    func(id int64) string { return fmt.Sprintf("%s/%d", c.base, id) },
		updateMethod: http.MethodPut,
		createURL:    c.base,
	}.upsert(ctx, body)
}
