package repoconfig

import (
	"bytes"
	"strings"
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
		"unknown key":           "colour: blue\n",
		"bad name":              "name: Not_Valid\n",
		"bad domain":            "domain: localhost\n",
		"bad domains":           "domains: [docs.example.com, localhost]\n",
		"domain and empty list": "domain: a.example.com\ndomains: []\n",
		"both domain keys":      "domain: a.example.com\ndomains: [b.example.com]\n",
		"duplicate domain":      "domains: [docs.example.com, Docs.Example.com.]\n",
		"bad status":            "redirects: [{from: /a, to: /b, status: 200}]\n",
		"relative from":         "redirects: [{from: a, to: /b}]\n",
		"set-cookie":            "headers: [{for: /*, set: {Set-Cookie: a=b}}]\n",
		"hop-by-hop":            "headers: [{for: /*, set: {Connection: close}}]\n",
		"not_found escape":      "not_found: ../etc/passwd\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: want an error for %q", name, bad)
		}
	}
}

func TestProjectNameLimit(t *testing.T) {
	name := strings.Repeat("a", 48)
	if _, err := Parse([]byte("name: " + name)); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte("name: " + name + "a")); err == nil {
		t.Fatal("accepted a 49-character project name")
	}
}

func TestUnknownKeyError(t *testing.T) {
	for in, want := range map[string]string{
		"colour: blue\n":                        "forge-pages.yml: line 1: field colour is not a known setting",
		"redirects: [{from: /a, to: /b, x: 1}]": "forge-pages.yml: line 1: field x is not a known setting in Redirect",
	} {
		if _, err := Parse([]byte(in)); err == nil || err.Error() != want {
			t.Errorf("Parse(%q) = %v, want %q", in, err, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	r := Repo{Domain: "Docs.Example.com.", Redirects: []Redirect{{From: "/a", To: "/b"}, {From: "/c", To: "/d", Status: 302}}}
	r.Normalize()
	if len(r.Domains) != 1 || r.Domains[0] != "docs.example.com" || r.Redirects[0].Status != 301 || r.Redirects[1].Status != 302 {
		t.Fatalf("normalized: %+v", r)
	}
}

func TestDomains(t *testing.T) {
	for in, want := range map[string][]string{
		"domain: Docs.Example.com.\n":                             {"docs.example.com"},
		"domains: [Project.com., www.project.com, project.dev]\n": {"project.com", "www.project.com", "project.dev"},
		"domains:\n  - project.com\n":                             {"project.com"},
		"spa: true\n":                                             nil,
	} {
		r, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if r.Domain != "" || strings.Join(r.Domains, ",") != strings.Join(want, ",") {
			t.Errorf("Parse(%q): domain %q, domains %q, want domains %q", in, r.Domain, r.Domains, want)
		}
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
		p, err := ParsePattern(tc.pattern)
		if err != nil {
			t.Fatal(err)
		}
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

func TestRedirectTargetsStayOnSite(t *testing.T) {
	p, err := ParsePattern("/go/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []string{"/go//evil.example", "/go/\\evil.example", "/go/\\/evil.example"} {
		params, ok := p.Match(req)
		if !ok {
			t.Fatalf("%s did not match", req)
		}
		if got := Expand("/:splat", params); got != "/evil.example" && got != "/evil.example/" {
			t.Errorf("Expand(/:splat) for %s = %q, want a same-site path", req, got)
		}
	}
	if got := Expand("https://other.example/:splat", map[string]string{"splat": "/x"}); got != "https://other.example//x" {
		t.Errorf("absolute target changed: %q", got)
	}
	for _, from := range []string{"//x", "/\\x"} {
		if _, err := ParsePattern(from); err == nil {
			t.Errorf("ParsePattern(%q) accepted", from)
		}
	}
	for _, to := range []string{"//evil.example", "/\\evil.example"} {
		r := Repo{Redirects: []Redirect{{From: "/a", To: to}}}
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "another host") {
			t.Errorf("Validate accepted redirect to %q: %v", to, err)
		}
	}
}
