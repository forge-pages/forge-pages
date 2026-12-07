package format

import (
	"testing"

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
	n := apitypes.Namespace{Namespace: "github.com/acme", Kind: "org", Members: []apitypes.NamespaceMember{
		{Identity: "github.com/alice", AccountName: "alice", Status: apitypes.MemberOwner},
		{Identity: "github.com/dave", AccountName: "dave", Status: apitypes.MemberNotOwner},
	}}
	if got := Members(n); got != "alice (github.com/alice), dave (github.com/dave) ⚠ no longer owner" {
		t.Fatal(got)
	}
	if got := MembersSummary(n); got != "dave ⚠ no longer owner, alice" {
		t.Fatal(got)
	}
	if got := Members(apitypes.Namespace{}); got != "⚠ no members" {
		t.Fatal(got)
	}
	n.Result = apitypes.NamespaceJoined
	if got := EnableMessage(n); got != "Joined github.com/acme. Members: "+Members(n)+"." {
		t.Fatal(got)
	}
	if got := MembershipMessage("Left x.", apitypes.MembershipChange{Disabled: true}); got != "Left x. It was a personal namespace, so it's disabled now." {
		t.Fatal(got)
	}
}
