package cli

import (
	"bytes"
	"testing"
)

func TestVersionFlagMatchesCommand(t *testing.T) {
	run := func(args ...string) string {
		var out bytes.Buffer
		g := &Globals{Stdout: &out, Stderr: &out}
		root := NewRoot(g)
		root.SetOut(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	cmd, flag := run("version"), run("--version")
	if cmd == "" || flag != cmd {
		t.Fatalf("--version = %q, version = %q", flag, cmd)
	}
}
