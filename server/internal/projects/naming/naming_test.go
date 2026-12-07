package naming

import (
	"strings"
	"testing"
)

func TestDefault(t *testing.T) {
	tests := []struct{ host, path, want string }{
		{"github.com", "acme/docs", "docs-acme"},
		{"gitlab.com", "acme/web/docs", "docs-web-acme"},
		{"github.com", "Acme/My_Docs.io", "my-docs-io-acme"},
		{"github.com", "--x--/__y__", "y-x"},
		{"github.com", "my-docs/acme", "acme-my-docs"},
		{"github.com", "ünï/çødé", "d-n"},
	}
	for _, tt := range tests {
		if got := Default(tt.host, tt.path); got != tt.want {
			t.Errorf("Default(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func TestDefaultLong(t *testing.T) {
	long := strings.Repeat("a", 40) + "/" + strings.Repeat("b", 40)
	got := Default("github.com", long)
	if len(got) != 63 {
		t.Fatalf("len = %d (%q)", len(got), got)
	}
	if err := Validate(got); err != nil {
		t.Fatal(err)
	}
	other := Default("gitlab.com", long)
	if got == other {
		t.Fatal("hash must include the forge host")
	}
	// prefix ending in '-' is trimmed before the hash
	p := strings.Repeat("a", 55) + "/" + strings.Repeat("b", 20)
	if got := Default("github.com", p); strings.Contains(got, "--") {
		t.Fatalf("double dash in %q", got)
	}
}

func TestValidate(t *testing.T) {
	for _, bad := range []string{"", "api", "www", "-x", "x-", "UPPER", "a_b", strings.Repeat("a", 64), "xn--abc"} {
		if Validate(bad) == nil {
			t.Errorf("Validate(%q) should fail", bad)
		}
	}
	for _, good := range []string{"docs", "docs-acme", "a", "pr-1"} {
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
		name := Default("github.com", s)
		if len(name) > MaxLen || strings.Contains(name, "--") || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
			t.Fatalf("Default(%q) = %q is not a valid label", s, name)
		}
		for _, r := range name {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				t.Fatalf("Default(%q) = %q contains %q", s, name, r)
			}
		}
	})
}
