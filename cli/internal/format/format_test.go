package format

import (
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestMatch(t *testing.T) {
	if !Match("", "x") || !Match("Acme  SPA", "spa-acme", "fakeforge/acme/spa") || Match("acme blog", "spa-acme") {
		t.Fatal("Match")
	}
}

func TestTruncate(t *testing.T) {
	for _, tc := range []struct {
		in    string
		width int
		want  string
	}{
		{"hello", 10, "hello"},
		{"hello world", 6, "hello…"},
		{"⚠ warning", 4, "⚠ w…"},
		{"abc", 1, "abc"},
	} {
		if got := Truncate(tc.in, tc.width); got != tc.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
		}
	}
}

func TestSmallHelpers(t *testing.T) {
	if ShortSHA("") != "-" || ShortSHA("abc") != "abc" || len(ShortSHA("0123456789abcdef0123")) != SHALength {
		t.Fatal("ShortSHA")
	}
	if Bytes(512) != "512 B" || Bytes(1536) != "1.5 KiB" || Bytes(3<<20) != "3.0 MiB" {
		t.Fatal(Bytes(512), Bytes(1536), Bytes(3<<20))
	}
	one := int64(1)
	if AccountLabel(&one, "alice") != "alice" || AccountLabel(&one, "") != "(removed)" || AccountLabel(nil, "") != "-" {
		t.Fatal("AccountLabel")
	}
}

func TestNamespaceMessages(t *testing.T) {
	n := apitypes.Namespace{Namespace: "github.com/acme", Kind: "org", MemberCount: 2}
	if got := Members(n); got != "2 members" {
		t.Fatal(got)
	}
	if got := Members(apitypes.Namespace{MemberCount: 1}); got != "1 member" {
		t.Fatal(got)
	}
	if got := Members(apitypes.Namespace{}); got != "⚠ no members" {
		t.Fatal(got)
	}
	n.Result = apitypes.NamespaceJoined
	if got := EnableMessage(n); got != "Joined github.com/acme, which has 2 members now." {
		t.Fatal(got)
	}
	if got := MembershipMessage("Left x.", apitypes.MembershipChange{Disabled: true}); got != "Left x. It was a personal namespace, so it's disabled now." {
		t.Fatal(got)
	}
}

func TestRef(t *testing.T) {
	for in, want := range map[string]string{
		"refs/heads/main": "main", "refs/heads/feature/login": "feature/login", "refs/tags/v1.2": "v1.2",
		"refs/pull/42/merge": "PR 42", "refs/merge-requests/7/head": "PR 7", "refs/pull/x/merge": "refs/pull/x/merge",
		"refs/pull/42/anything": "refs/pull/42/anything", "refs/pull/42": "refs/pull/42", "refs/merge-requests/7/train": "PR 7",
		"refs/heads/\x1b]0;x\a\u202e": "\ufffd]0;x\ufffd\ufffd",
		"refs/heads/":                 "refs/heads/", "refs/notes/x": "refs/notes/x", "main": "main", "": "",
	} {
		if got := Ref(in); got != want {
			t.Errorf("Ref(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrintable(t *testing.T) {
	if got := Printable("a\nb\tc é 日\x1b[2J\u009b\x9b\u202e"); got != "a b c é 日\ufffd[2J\ufffd\ufffd\ufffd" {
		t.Fatalf("%q", got)
	}
	if got := PrintableText("a\r\n\tb\x1b[2J\u202e"); got != "a \n\tb\ufffd[2J\ufffd" {
		t.Fatalf("%q", got)
	}
	if got := ShortSHA("\x1b[2Jabcdefghijkl"); got != "\ufffd[2Jabcdefgh" {
		t.Fatalf("%q", got)
	}
	d := apitypes.Deployment{CommitSHA: "\x1b[2J", Ref: "\x1b[2J", Environment: "production", CI: &apitypes.DeploymentCI{Workflow: "a\nCommit: x", Actor: "\a"}}
	for _, f := range DeploymentFields(d) {
		if strings.ContainsFunc(f.Value, unicode.IsControl) {
			t.Errorf("%s: %q", f.Name, f.Value)
		}
	}
}

// A long text must not take quadratic time: it would block the TUI.
func TestTruncateLong(t *testing.T) {
	for in, want := range map[string]string{"short": "short", "exactly ten": "exactly t…", "日本語日本語": "日本語日…"} {
		if got := Truncate(in, 10); got != want {
			t.Errorf("Truncate(%q) = %q, want %q", in, got, want)
		}
	}
	start := time.Now()
	if got := Truncate(strings.Repeat("a", 1<<20), 80); len(got) != 79+len("…") {
		t.Fatal(len(got))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
}

func TestDeploymentFields(t *testing.T) {
	if Run(nil) != "" || Run(&apitypes.DeploymentCI{}) != "" || Run(&apitypes.DeploymentCI{RunID: "555"}) != "#555" ||
		Run(&apitypes.DeploymentCI{RunID: "555", RunNumber: "12"}) != "#12" {
		t.Fatal("Run")
	}
	for _, tc := range []struct {
		d       apitypes.Deployment
		by, sub string
	}{
		{apitypes.Deployment{CreatedBy: "oidc:repo:a", CI: &apitypes.DeploymentCI{Actor: "alice", Subject: "repo:a"}}, "alice", "repo:a"},
		{apitypes.Deployment{CreatedBy: "oidc:repo:a"}, "", "repo:a"},
		{apitypes.Deployment{CreatedBy: "token:5"}, "project token 5", ""},
		{apitypes.Deployment{}, "", ""},
	} {
		values := map[string]string{}
		for _, f := range DeploymentFields(tc.d) {
			if f.Value == "" {
				t.Errorf("%+v: %s has no value", tc.d, f.Name)
			}
			values[f.Name] = f.Value
		}
		if values["Triggered by"] != tc.by || values["CI subject"] != tc.sub {
			t.Errorf("%+v: %v", tc.d, values)
		}
	}
}
