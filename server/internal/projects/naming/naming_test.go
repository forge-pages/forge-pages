package naming

import (
	"slices"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	tests := []struct {
		host, path string
		want       []string
	}{
		{"github.com", "acme/docs", []string{"docs", "docs-acme"}},
		{"gitlab.com", "acme/web/docs", []string{"docs", "docs-web-acme"}},
		{"github.com", "Acme/My_Docs.io", []string{"my-docs-io", "my-docs-io-acme"}},
		{"github.com", "--x--/__y__", []string{"y", "y-x"}},
		{"github.com", "my-docs/acme", []string{"acme", "acme-my-docs"}},
		{"github.com", "ünï/çødé", []string{"d", "d-n"}},
		{"github.com", "docs", []string{"docs"}},
	}
	for _, tt := range tests {
		if got := Defaults(tt.host, tt.path); !slices.Equal(got, tt.want) {
			t.Errorf("Defaults(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func TestDefaultsLong(t *testing.T) {
	long := strings.Repeat("a", 30) + "/" + strings.Repeat("b", 30)
	got := Defaults("github.com", long)[1]
	if len(got) != MaxLen {
		t.Fatalf("len = %d (%q)", len(got), got)
	}
	if err := Validate(got); err != nil {
		t.Fatal(err)
	}
	other := Defaults("gitlab.com", long)[1]
	if got == other {
		t.Fatal("hash must include the forge host")
	}
	// prefix ending in '-' is trimmed before the hash
	p := strings.Repeat("a", 20) + "/" + strings.Repeat("b", MaxLen-8) // the cut lands right after the "-"
	if got := Defaults("github.com", p)[1]; strings.Contains(got, "--") {
		t.Fatalf("double dash in %q", got)
	}
	// an over-long repo name is hashed too
	if got := Defaults("github.com", "acme/"+strings.Repeat("c", 70))[0]; len(got) != MaxLen {
		t.Fatalf("len = %d (%q)", len(got), got)
	}
}

func TestValidate(t *testing.T) {
	for _, bad := range []string{"", "api", "www", "-x", "x-", "UPPER", "a_b", strings.Repeat("a", MaxLen+1), "xn--abc", "pr-1--docs", "pr-0--x"} {
		if Validate(bad) == nil {
			t.Errorf("Validate(%q) should fail", bad)
		}
	}
	for _, good := range []string{"docs", "docs-acme", "a", "pr-1", "pr-1-docs", "a--b", strings.Repeat("a", MaxLen)} {
		if err := Validate(good); err != nil {
			t.Errorf("Validate(%q): %v", good, err)
		}
	}
}

func FuzzNormalize(f *testing.F) {
	for _, s := range []string{"acme/docs", "Ä-ß/..", "a--b", strings.Repeat("x/", 50)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.Trim(s, "/") == "" {
			return
		}
		for _, name := range Defaults("github.com", s) {
			if len(name) > MaxLen || strings.Contains(name, "--") || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
				t.Fatalf("Defaults(%q) = %q is not a valid label", s, name)
			}
			for _, r := range name {
				if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
					t.Fatalf("Defaults(%q) = %q contains %q", s, name, r)
				}
			}
		}
	})
}
