package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const minimal = `
public_url: https://pages.example.com/
base_domain: Pages.Example.com.
forges:
  - host: github.com
    type: github
`

func TestParseDefaults(t *testing.T) {
	c, err := Parse([]byte(minimal))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicURL != "https://pages.example.com" || c.BaseDomain != "pages.example.com" {
		t.Fatalf("normalisation: %q %q", c.PublicURL, c.BaseDomain)
	}
	if c.OIDC.Audience != "https://pages.example.com" {
		t.Fatalf("audience defaults to public_url, got %q", c.OIDC.Audience)
	}
	f, ok := c.Forge("github.com")
	if !ok || f.APIURL != "https://api.github.com" || f.OIDCIssuer != "https://token.actions.githubusercontent.com" {
		t.Fatalf("github defaults: %+v", f)
	}
	if f.LoginEnabled() {
		t.Fatal("login without an OAuth app")
	}
	if c.Production.KeepDeployments != 3 || c.Previews.TTL.D() != 30*24*time.Hour || c.Limits.MaxUploadSize != 500<<20 {
		t.Fatalf("defaults: %+v %+v %+v", c.Production, c.Previews, c.Limits)
	}
	if c.SiteURL("docs.pages.example.com") != "https://docs.pages.example.com" {
		t.Fatalf("SiteURL %q", c.SiteURL("docs.pages.example.com"))
	}
}

func TestParseErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown key":       {minimal + "colour: blue\n", "colour"},
		"no public_url":     {"base_domain: x.org\n", "public_url"},
		"bad base_domain":   {"public_url: https://x.org\nbase_domain: https://x.org\n", "base_domain"},
		"unknown forge":     {"public_url: https://x.org\nbase_domain: x.org\nforges:\n  - host: x\n    type: svn\n", "svn"},
		"duplicate forge":   {minimal + "  - host: github.com\n    type: github\n", "github.com"},
		"oauth without key": {"public_url: https://x.org\nbase_domain: x.org\nforges:\n  - host: github.com\n    type: github\n    oauth: {client_id: a, client_secret: b}\n", "encryption_key"},
		"bad duration":      {minimal + "previews:\n  ttl: soon\n", "soon"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yml")
	secret := filepath.Join(dir, "key")
	if err := os.WriteFile(secret, []byte("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yml := minimal + "    oauth:\n      client_id: ${GH_CLIENT_ID}\n      client_secret: ${GH_SECRET:-fallback}\n"
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CLIENT_ID", "Iv1.abc")
	t.Setenv("FORGE_PAGES_ENCRYPTION_KEY_FILE", secret)
	t.Setenv("FORGE_PAGES_DATA_DIR", "/srv/pages")
	t.Setenv("FORGE_PAGES_PREVIEWS_TTL", "7d")
	t.Setenv("FORGE_PAGES_LIMITS_MAX_UPLOAD_SIZE", "1GiB")
	t.Setenv("FORGE_PAGES_DOMAINS_SERVER_ADDRESSES", "203.0.113.1, 2001:db8::1")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := c.Forge("github.com")
	if f.OAuth.ClientID != "Iv1.abc" || f.OAuth.ClientSecret != "fallback" {
		t.Fatalf("expansion: %+v", f.OAuth)
	}
	if len(c.EncryptionKeyBytes()) != 32 || c.DataDir != "/srv/pages" || c.Previews.TTL.D() != 7*24*time.Hour ||
		c.Limits.MaxUploadSize != 1<<30 || len(c.Domains.ServerAddresses) != 2 {
		t.Fatalf("env overrides: %+v", c)
	}

	// Unset variables without a default are an error, not an empty string.
	if err := os.WriteFile(path, []byte(minimal+"    oauth:\n      client_id: ${NOPE_NOT_SET}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "NOPE_NOT_SET") {
		t.Fatalf("want an unset-variable error, got %v", err)
	}

	// Env-only configuration.
	t.Setenv("FORGE_PAGES_PUBLIC_URL", "https://p.example.org")
	t.Setenv("FORGE_PAGES_BASE_DOMAIN", "p.example.org")
	if _, err := Load(""); err != nil {
		t.Fatalf("env-only config: %v", err)
	}
}

func TestUnits(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "1d12h": 36 * time.Hour, "90m": 90 * time.Minute, "10s": 10 * time.Second} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "d", "-1d", "1x"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q) should fail", bad)
		}
	}
	for in, want := range map[string]int64{"500MiB": 500 << 20, "2GiB": 2 << 30, "100": 100, "10KiB": 10 << 10, "1MB": 1_000_000} {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("ParseByteSize(%q) = %v, %v", in, got, err)
		}
	}
}

func TestRepoConfig(t *testing.T) {
	r, err := ParseRepo([]byte(`
name: docs
domain: Docs.Example.com
spa: true
not_found: 404.html
redirects:
  - {from: /blog/*, to: /posts/:splat}
headers:
  - for: /assets/*
    set: {Cache-Control: immutable}
`))
	if err != nil {
		t.Fatal(err)
	}
	if r.Redirects[0].Status != 301 || !r.CleanURLsEnabled() {
		t.Fatalf("defaults: %+v", r)
	}
	for name, bad := range map[string]string{
		"unknown key":      "colour: blue\n",
		"bad name":         "name: Not_Valid\n",
		"bad domain":       "domain: localhost\n",
		"bad status":       "redirects: [{from: /a, to: /b, status: 200}]\n",
		"relative from":    "redirects: [{from: a, to: /b}]\n",
		"set-cookie":       "headers: [{for: /*, set: {Set-Cookie: a=b}}]\n",
		"hop-by-hop":       "headers: [{for: /*, set: {Connection: close}}]\n",
		"not_found escape": "not_found: ../etc/passwd\n",
	} {
		if _, err := ParseRepo([]byte(bad)); err == nil {
			t.Errorf("%s: want an error for %q", name, bad)
		}
	}
	if _, err := LoadRepo(filepath.Join(t.TempDir(), "missing.yml"), false); err != nil {
		t.Fatalf("a missing optional config is fine: %v", err)
	}
	if _, err := LoadRepo(filepath.Join(t.TempDir(), "missing.yml"), true); err == nil {
		t.Fatal("a missing --config file should fail")
	}
}

func TestLegacyConfigNames(t *testing.T) {
	t.Setenv("GIT_PAGES_PUBLIC_URL", "https://pages.example.com")
	t.Setenv("GIT_PAGES_BASE_DOMAIN", "pages.example.com")
	t.Setenv("FORGE_PAGES_BASE_DOMAIN", "sites.example.com")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicURL != "https://pages.example.com" || cfg.BaseDomain != "sites.example.com" {
		t.Fatalf("unexpected config precedence: %s, %s", cfg.PublicURL, cfg.BaseDomain)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, RepoFileName)
	if err := os.WriteFile(filepath.Join(dir, "git-pages.yml"), []byte("spa: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := LoadRepo(path, false)
	if err != nil || !legacy.SPA {
		t.Fatalf("legacy repo config: %+v, %v", legacy, err)
	}
	if err := os.WriteFile(path, []byte("spa: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := LoadRepo(path, false)
	if err != nil || current.SPA {
		t.Fatalf("current repo config: %+v, %v", current, err)
	}
}

func FuzzParseRepo(f *testing.F) {
	f.Add("")
	f.Add("name: docs\ndomain: docs.example.com\nspa: true\nclean_urls: false\n")
	f.Add("redirects: [{from: /blog/*, to: /posts/:splat}]\nheaders: [{for: /*, set: {X-Frame-Options: DENY}}]")
	f.Add("headers: [{for: /*, set: {Set-Cookie: a=b}}]")
	f.Fuzz(func(t *testing.T, input string) {
		cfg, err := ParseRepo([]byte(input))
		if err != nil {
			return
		}
		encoded, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip, err := ParseRepo(encoded)
		if err != nil {
			t.Fatal(err)
		}
		// YAML may omit empty lists. Compare the effective serialized config.
		encodedAgain, err := yaml.Marshal(roundTrip)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(encoded, encodedAgain) {
			t.Fatal("repo config changed after a parse and serialization round trip")
		}
	})
}

func TestPatterns(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		ok            bool
		params        map[string]string
	}{
		{"/blog/*", "/blog/a/b", true, map[string]string{"splat": "a/b"}},
		{"/blog/*", "/blog", true, map[string]string{"splat": ""}},
		{"/docs/:page", "/docs/intro", true, map[string]string{"page": "intro"}},
		{"/docs/:page", "/docs/intro/x", false, nil},
		{"/old-page", "/old-page/", true, map[string]string{}},
		{"/old-page", "/other", false, nil},
	} {
		p := MustPattern(tc.pattern)
		params, ok := p.Match(tc.path)
		if ok != tc.ok {
			t.Errorf("%s ~ %s = %v, want %v", tc.pattern, tc.path, ok, tc.ok)
			continue
		}
		for k, v := range tc.params {
			if params[k] != v {
				t.Errorf("%s ~ %s: %s = %q, want %q", tc.pattern, tc.path, k, params[k], v)
			}
		}
	}
	if got := Expand("/posts/:splat?from=:page", map[string]string{"splat": "a/b", "page": "x"}); got != "/posts/a/b?from=x" {
		t.Errorf("Expand = %q", got)
	}
}

func TestExpandEnvSkipsComments(t *testing.T) {
	lookup := func(k string) (string, bool) {
		if k == "SET" {
			return "value", true
		}
		return "", false
	}
	in := "# ${VAR} references are expanded\na: ${SET} # not ${THIS}\nb: \"x # ${SET}\"\nc: ${UNSET:-d}\n"
	out, err := expandEnv([]byte(in), lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := "# ${VAR} references are expanded\na: value # not ${THIS}\nb: \"x # value\"\nc: d\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if _, err := expandEnv([]byte("a: ${UNSET}\n"), lookup); err == nil {
		t.Fatal("unset variable accepted")
	}
}
