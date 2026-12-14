package hosts

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		host string
		kind Kind
		name string
		pr   int
	}{
		{"pages.test", Base, "", 0},
		{"docs-acme.pages.test", Production, "docs-acme", 0},
		{"pr-42--docs-acme.pages.test", Preview, "docs-acme", 42},
		{"pr-1--a--b.pages.test", Preview, "a--b", 1},
		{"pr-1--2048-game.pages.test", Preview, "2048-game", 1},
		{"pr-1.pages.test", Production, "pr-1", 0},
		{"pr-1-docs.pages.test", Production, "pr-1-docs", 0},
		{"pr-0--docs.pages.test", Invalid, "", 0},
		{"pr-01--docs.pages.test", Invalid, "", 0},
		{"pr-12345678901--docs.pages.test", Invalid, "", 0},
		{"pr-1---docs.pages.test", Invalid, "", 0},
		{"pr-42.docs.pages.test", Invalid, "", 0}, // the old two-level scheme
		{"a.b.c.pages.test", Invalid, "", 0},
		{"x.y.docs.pages.test", Invalid, "", 0},
		{"foo.docs.pages.test", Invalid, "", 0},
		{"evilpages.test", Other, "", 0},
		{"Bad_Label.pages.test", Invalid, "", 0},
		{"docs.tool.com", Other, "", 0},
		{"xpages.test", Other, "", 0},
	} {
		k, n, pr := Parse(tt.host, "pages.test")
		if k != tt.kind || n != tt.name || pr != tt.pr {
			t.Errorf("Parse(%q) = %v %q %d", tt.host, k, n, pr)
		}
	}
	if Normalize("Docs-Acme.Pages.Test.:8080") != "docs-acme.pages.test" {
		t.Error("Normalize")
	}
}

func TestBuildRoundTrips(t *testing.T) {
	for _, pr := range []int{0, 7} {
		host := Site("docs", pr, "pages.test")
		kind, name, got := Parse(host, "pages.test")
		if name != "docs" || got != pr || (pr == 0) != (kind == Production) {
			t.Errorf("Site(docs, %d) = %q parses as %v %q %d", pr, host, kind, name, got)
		}
	}
	if Site("docs", 7, "pages.test") != "pr-7--docs.pages.test" || Site("docs", 0, "pages.test") != "docs.pages.test" {
		t.Error("unexpected host format")
	}
	for name, want := range map[string]bool{"pr-1--x": true, "pr-0--x": true, "pr-1": false, "pr-1-x": false, "x-pr-1--y": false, "pr--x": false} {
		if LooksLikePreview(name) != want {
			t.Errorf("LooksLikePreview(%q) = %v", name, !want)
		}
	}
	if !UnderBase("pages.test", "pages.test") || !UnderBase("a.pages.test", "pages.test") || UnderBase("xpages.test", "pages.test") {
		t.Error("UnderBase")
	}
}

func FuzzParseHost(f *testing.F) {
	const base = "pages.test"
	for _, host := range []string{
		"pages.test", "Docs.Pages.Test.:8080", "PR-42--Docs.Pages.Test:443", "pr-0--docs.pages.test",
		"pr-2147483647--docs.pages.test", "pr-12345678901--docs.pages.test", "pr-1--pr-2--x.pages.test",
		"pr-42.docs.pages.test", "evilpages.test", "docs.tool.com",
		".pages.test", "a.b.c.pages.test", "bad_label.pages.test", "[::1]:8080", "",
	} {
		f.Add(host)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		host := Normalize(raw)
		kind, name, pr := Parse(host, base)
		if (kind == Base) != (host == base) {
			t.Fatalf("Parse(%q) classified the base incorrectly: %v", host, kind)
		}
		switch kind {
		case Production, Preview:
			if !UnderBase(host, base) || name == "" || (pr > 0) != (kind == Preview) {
				t.Fatalf("Parse(%q) = %v %q %d", host, kind, name, pr)
			}
			site := strings.ToUpper(Site(name, pr, base)) + ".:8080"
			if k, n, p := Parse(Normalize(site), base); k != kind || n != name || p != pr {
				t.Fatalf("Parse(Normalize(%q)) = %v %q %d, want %v %q %d", site, k, n, p, kind, name, pr)
			}
		case Base, Other, Invalid:
			if name != "" || pr != 0 {
				t.Fatalf("Parse(%q) returned a project or preview for %v: %q %d", host, kind, name, pr)
			}
		default:
			t.Fatalf("Parse(%q) returned unknown kind %v", host, kind)
		}
	})
}
