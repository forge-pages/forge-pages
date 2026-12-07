package repoconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRepoConfig(t *testing.T) {
	r, err := Parse([]byte(`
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
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: want an error for %q", name, bad)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yml"), false); err != nil {
		t.Fatalf("a missing optional config is fine: %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yml"), true); err == nil {
		t.Fatal("a missing --config file should fail")
	}
}

func TestLegacyFileName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(filepath.Join(dir, "git-pages.yml"), []byte("spa: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Load(path, false)
	if err != nil || !legacy.SPA {
		t.Fatalf("legacy repo config: %+v, %v", legacy, err)
	}
	if err := os.WriteFile(path, []byte("spa: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := Load(path, false)
	if err != nil || current.SPA {
		t.Fatalf("current repo config: %+v, %v", current, err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("")
	f.Add("name: docs\ndomain: docs.example.com\nspa: true\nclean_urls: false\n")
	f.Add("redirects: [{from: /blog/*, to: /posts/:splat}]\nheaders: [{for: /*, set: {X-Frame-Options: DENY}}]")
	f.Add("headers: [{for: /*, set: {Set-Cookie: a=b}}]")
	f.Fuzz(func(t *testing.T, input string) {
		cfg, err := Parse([]byte(input))
		if err != nil {
			return
		}
		encoded, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip, err := Parse(encoded)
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
