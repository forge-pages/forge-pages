package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestCommentFlags(t *testing.T) {
	for args, want := range map[string]commentMode{
		"":                 commentAuto,
		"--comment":        commentAlways,
		"--comment=never":  commentNever,
		"--comment=auto":   commentAuto,
		"--comment=false":  commentNever,
		"--no-comment":     commentNever,
		"--comment=always": commentAlways,
	} {
		cmd := &cobra.Command{Use: "x"}
		o := &ciOpts{}
		o.commentFlags(cmd)
		if err := cmd.ParseFlags(strings.Fields(args)); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if o.comment != want {
			t.Errorf("%q: %s, want %s", args, o.comment, want)
		}
	}
	cmd := deployCmd(&Globals{})
	if err := cmd.ParseFlags([]string{"--comment=maybe"}); err == nil {
		t.Fatal("an unknown mode must fail")
	}
}

func TestEmit(t *testing.T) {
	for _, tc := range []struct {
		json, quiet bool
		want        string
	}{
		{false, false, "Deploy token 1\n"},
		{false, true, "fp_secret\n"},
		{true, false, "{\n  \"token\": \"fp_secret\"\n}\n"},
		{true, true, "{\n  \"token\": \"fp_secret\"\n}\n"},
	} {
		var out bytes.Buffer
		g := &Globals{JSON: tc.json, Quiet: tc.quiet, Stdout: &out}
		g.emitResult(map[string]string{"token": "fp_secret"}, "fp_secret", func(w io.Writer) { fmt.Fprintln(w, "Deploy token 1") })
		if out.String() != tc.want {
			t.Errorf("json=%v quiet=%v: %q, want %q", tc.json, tc.quiet, out.String(), tc.want)
		}
		out.Reset()
		g.emit(noContent, func(w io.Writer) { fmt.Fprintln(w, "done") })
		if want := map[bool]string{true: "{}\n", false: map[bool]string{true: "", false: "done\n"}[tc.quiet]}[tc.json]; out.String() != want {
			t.Errorf("emit json=%v quiet=%v: %q, want %q", tc.json, tc.quiet, out.String(), want)
		}
	}
}

func TestConfirm(t *testing.T) {
	for in, want := range map[string]error{"y\n": nil, "YES\n": nil, "n\n": errAborted, "\n": errAborted, "": errAborted} {
		g := &Globals{Stdin: strings.NewReader(in), Stderr: &bytes.Buffer{}}
		if err := g.confirm(false, "Sure?"); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
	// One reader serves every prompt of a run.
	g := &Globals{Stdin: strings.NewReader("y\nnew name\n"), Stderr: &bytes.Buffer{}}
	if err := g.confirm(false, "Sure?"); err != nil {
		t.Fatal(err)
	}
	if s, err := g.prompts().line("Name: "); err != nil || s != "new name" {
		t.Fatalf("%q %v", s, err)
	}
}

func TestLoadRepoConfig(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if cfg, err := loadRepoConfig(""); err != nil || cfg.SPA {
		t.Fatalf("a missing optional config is fine: %+v %v", cfg, err)
	}
	if _, err := loadRepoConfig(filepath.Join(dir, "missing.yml")); err == nil {
		t.Fatal("a missing --config file must fail")
	}
	if err := os.WriteFile("forge-pages.yml", []byte("spa: true\ndomain: Docs.Example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := loadRepoConfig(""); err != nil || !cfg.SPA || len(cfg.Domains) != 1 || cfg.Domains[0] != "docs.example.com" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestPreviewNumber(t *testing.T) {
	if previewNumber(apitypes.DeployResult{Preview: 7, Environment: "pr-3"}) != 7 ||
		previewNumber(apitypes.DeployResult{Environment: "pr-3"}) != 3 ||
		previewNumber(apitypes.DeployResult{Environment: apitypes.EnvironmentProduction}) != 0 {
		t.Fatal("previewNumber")
	}
}
