// Package repoconfig is the repo config, forge-pages.yml (spec 5.2): written by the CLI and
// validated again by the server on every deploy.
package repoconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the default repo config file name.
const FileName = "forge-pages.yml"

// Repo is the optional repo config, forge-pages.yml (spec 5.2).
type Repo struct {
	// Project-level, applied on production deploys only.
	Name string `yaml:"name,omitempty" json:"name,omitempty"`
	// Domains are the custom domains; the first is the primary, the others redirect to it
	// (ADR-0010). Domain is shorthand for a single entry: Normalize moves it into Domains.
	Domains []string `yaml:"domains,omitempty" json:"domains,omitempty"`
	Domain  string   `yaml:"domain,omitempty" json:"domain,omitempty"`

	// Deployment-level.
	SPA       bool         `yaml:"spa,omitempty" json:"spa,omitempty"`
	CleanURLs *bool        `yaml:"clean_urls,omitempty" json:"clean_urls,omitempty"`
	NotFound  string       `yaml:"not_found,omitempty" json:"not_found,omitempty"`
	Redirects []Redirect   `yaml:"redirects,omitempty" json:"redirects,omitempty"`
	Headers   []HeaderRule `yaml:"headers,omitempty" json:"headers,omitempty"`
}

// Redirect is one redirect rule.
type Redirect struct {
	From   string `yaml:"from" json:"from"`
	To     string `yaml:"to" json:"to"`
	Status int    `yaml:"status,omitempty" json:"status,omitempty"`
}

// HeaderRule sets headers for matching paths.
type HeaderRule struct {
	For string            `yaml:"for" json:"for"`
	Set map[string]string `yaml:"set" json:"set"`
}

// CleanURLsEnabled defaults to true.
func (r *Repo) CleanURLsEnabled() bool { return r.CleanURLs == nil || *r.CleanURLs }

// NotFoundPage returns the custom 404 file (default 404.html).
func (r *Repo) NotFoundPage() string {
	if r.NotFound == "" {
		return "404.html"
	}
	return r.NotFound
}

// Parse parses forge-pages.yml strictly (unknown keys are errors), normalizes it and validates it.
func Parse(raw []byte) (*Repo, error) {
	var r Repo
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %s", FileName, yamlErrorText(err))
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

// yamlErrorText words a decoding error for people. yaml.v3 reports unknown keys (KnownFields) as
// "line N: field X not found in type repoconfig.Repo" entries of a *yaml.TypeError, naming the Go
// type; those entries name the setting instead. Other errors keep yaml.v3's text.
func yamlErrorText(err error) string {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err.Error()
	}
	msgs := make([]string, len(te.Errors))
	for i, m := range te.Errors {
		if before, typ, ok := strings.Cut(m, " not found in type repoconfig."); ok {
			m = before + " is not a known setting"
			if typ != "Repo" {
				m += " in " + typ
			}
		}
		msgs[i] = m
	}
	return strings.Join(msgs, "\n  ")
}

var (
	labelRe      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	headerNameRe = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
)

var forbiddenHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Proxy-Connection": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Set-Cookie": true, "Content-Length": true,
}

// MaxNameLen is the longest project name. Preview hosts are "pr-<n>--<name>" (ADR-0003), and with PR
// numbers of up to 10 digits that label must stay within the 63-character DNS label limit.
const MaxNameLen = 63 - len("pr-") - 10 - len("--")

// ValidLabel reports whether s is a valid DNS label.
func ValidLabel(s string) bool { return labelRe.MatchString(s) }

// ValidateName checks project name syntax. The server also checks for reserved names.
func ValidateName(name string) error {
	if !ValidLabel(name) || len(name) > MaxNameLen {
		return fmt.Errorf("name %q must be a DNS label: lowercase letters, digits and '-', at most %d characters", name, MaxNameLen)
	}
	return nil
}

// ValidDomain reports whether s looks like a fully qualified host name.
func ValidDomain(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if !labelRe.MatchString(l) {
			return false
		}
	}
	return true
}

// Normalize puts the repo config into its canonical form: domains lowercased without a trailing
// dot, the domain shorthand moved into domains (unless both are set, which check rejects), and
// the default status (301) on redirects that don't set one.
func (r *Repo) Normalize() {
	r.Domain = normalizeDomain(r.Domain)
	for i, d := range r.Domains {
		r.Domains[i] = normalizeDomain(d)
	}
	if r.Domain != "" && r.Domains == nil {
		r.Domains, r.Domain = []string{r.Domain}, ""
	}
	for i := range r.Redirects {
		if r.Redirects[i].Status == 0 {
			r.Redirects[i].Status = http.StatusMovedPermanently
		}
	}
}

func normalizeDomain(d string) string { return strings.ToLower(strings.TrimSuffix(d, ".")) }

// Validate normalizes the repo config (see Normalize), then checks it. Parse calls it, and the
// server calls it again on every deploy, on the config the client sent.
func (r *Repo) Validate() error {
	r.Normalize()
	return r.check()
}

// check validates a normalized repo config without changing it.
func (r *Repo) check() error {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	if r.Name != "" {
		if err := ValidateName(r.Name); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if r.Domain != "" {
		add("set either domain or domains, not both")
	}
	seen := map[string]bool{}
	for _, d := range r.Domains {
		switch {
		case !ValidDomain(d):
			add("domain %q is not a valid host name", d)
		case seen[d]:
			add("domain %q is listed twice", d)
		}
		seen[d] = true
	}
	if r.NotFound != "" {
		clean := path.Clean("/" + r.NotFound)
		if strings.Contains(r.NotFound, "..") || strings.HasPrefix(r.NotFound, "/") || clean == "/" {
			add("not_found must be a file path relative to the site root, got %q", r.NotFound)
		}
	}
	for i, rd := range r.Redirects {
		if _, err := ParsePattern(rd.From); err != nil {
			add("redirects[%d].from: %v", i, err)
		}
		switch {
		case isSiteRelative(rd.To):
		case strings.HasPrefix(rd.To, "/"):
			add("redirects[%d].to must not start with // or /\\ (a link to another host), got %q", i, rd.To)
		case strings.HasPrefix(rd.To, "http://"), strings.HasPrefix(rd.To, "https://"):
			if _, err := url.Parse(rd.To); err != nil {
				add("redirects[%d].to: %v", i, err)
			}
		default:
			add("redirects[%d].to must start with / or http(s)://, got %q", i, rd.To)
		}
		switch rd.Status {
		case 301, 302, 307, 308:
		default:
			add("redirects[%d].status must be 301, 302, 307 or 308, got %d", i, rd.Status)
		}
	}
	for i, h := range r.Headers {
		if _, err := ParsePattern(h.For); err != nil {
			add("headers[%d].for: %v", i, err)
		}
		if len(h.Set) == 0 {
			add("headers[%d].set must set at least one header", i)
		}
		for name, v := range h.Set {
			if !headerNameRe.MatchString(name) {
				add("headers[%d]: %q is not a valid header name", i, name)
			} else if forbiddenHeaders[http.CanonicalHeaderKey(name)] {
				add("headers[%d]: header %q can't be set", i, name)
			}
			if strings.ContainsAny(v, "\r\n\x00") {
				add("headers[%d]: value of %q contains control characters", i, name)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid forge-pages.yml:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}
