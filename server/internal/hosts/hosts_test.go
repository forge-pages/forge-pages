package hosts

import "testing"

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		host string
		kind Kind
		name string
		pr   int
	}{
		{"pages.test", Base, "", 0},
		{"docs-acme.pages.test", Production, "docs-acme", 0},
		{"pr-42.docs-acme.pages.test", Preview, "docs-acme", 42},
		{"pr-0.docs.pages.test", Invalid, "", 0},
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
	if Site("docs", 7, "pages.test") != "pr-7.docs.pages.test" || PreviewLabel(3) != "pr-3" {
		t.Error("unexpected host format")
	}
	if !UnderBase("pages.test", "pages.test") || !UnderBase("a.pages.test", "pages.test") || UnderBase("xpages.test", "pages.test") {
		t.Error("UnderBase")
	}
}
