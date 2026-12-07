package cli

import (
	"strings"
	"testing"
)

func keys(s string) []key { return parseKeys([]byte(s)) }

func TestParseKeys(t *testing.T) {
	got := keys("ab\x1b[A\x1b[B\x1bOA\r\x7f\x03\x15\tü\x1b[C")
	want := []string{"a", "b", keyUp, keyDown, keyUp, keyEnter, keyBackspace, keyAbort, keyClear, keyDown, "ü"}
	if len(got) != len(want) {
		t.Fatalf("got %d keys %+v, want %d", len(got), got, len(want))
	}
	for i, k := range got {
		name := k.name
		if name == "" {
			name = string(k.r)
		}
		if name != want[i] {
			t.Errorf("key %d = %q, want %q", i, name, want[i])
		}
	}
}

func TestPickerFilterAndMove(t *testing.T) {
	p := newPicker("Select a project", []Choice{
		{Value: "docs-acme", Label: "fakeforge/acme/docs"},
		{Value: "spa-acme", Label: "fakeforge/acme/spa"},
		{Value: "blog-alice", Label: "fakeforge/alice/blog"},
	})
	press := func(s string) pickResult {
		var r pickResult
		for _, k := range keys(s) {
			r = p.handle(k)
		}
		return r
	}
	press("\x1b[B\x1b[B\x1b[B") // wraps around
	if p.selected().Value != "docs-acme" {
		t.Fatalf("cursor wrap: %q", p.selected().Value)
	}
	press("acme spa") // all terms must match
	if len(p.matches) != 1 || p.selected().Value != "spa-acme" {
		t.Fatalf("filter: %+v", p.matches)
	}
	press("x")
	if len(p.matches) != 0 || press("\r") != pickContinue {
		t.Fatal("enter with no matches must not select")
	}
	press("\x7f\x15alice")
	if r := press("\r"); r != pickDone || p.selected().Value != "blog-alice" {
		t.Fatalf("select: %v %q", r, p.selected().Value)
	}
	if press("\x1b") != pickAbort {
		t.Fatal("esc must abort")
	}
}

func TestPickerViewScrollsAndTruncates(t *testing.T) {
	var cs []Choice
	for i := range 25 {
		cs = append(cs, Choice{Value: strings.Repeat("x", i+1), Label: strings.Repeat("label ", 20)})
	}
	p := newPicker("Pick", cs)
	for range 15 {
		p.handle(key{name: keyDown})
	}
	v := p.view(40)
	if len(v) != 1+pickerRows+1 || !strings.Contains(v[len(v)-1], "16/25") {
		t.Fatalf("view: %q", v)
	}
	if !strings.Contains(strings.Join(v, "\n"), "❯ "+strings.Repeat("x", 16)) {
		t.Fatal("cursor row not visible")
	}
	for _, l := range v[1 : len(v)-1] {
		if n := len([]rune(stripANSI(l))); n > 40 {
			t.Fatalf("line wider than the terminal (%d): %q", n, l)
		}
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestChooseNumbered(t *testing.T) {
	cs := []Choice{{Value: "a"}, {Value: "b"}}
	var out strings.Builder
	if v, err := chooseNumbered(strings.NewReader("2\n"), &out, "Pick", cs); err != nil || v != "b" {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := chooseNumbered(strings.NewReader("9\n"), &out, "Pick", cs); err == nil {
		t.Fatal("out of range accepted")
	}
}
