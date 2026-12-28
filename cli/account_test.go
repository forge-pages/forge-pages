package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCheckWebURL(t *testing.T) {
	for _, u := range []string{"https://github.com/acme/docs", "http://localhost:3000/a?b=c", "HTTPS://pages.test"} {
		if err := checkWebURL(u); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
	for _, u := range []string{"", "github.com/acme", "/etc/passwd", "file:///etc/passwd", "https:///x", "https://:443", "https:opaque", "javascript:alert(1)", "ssh://host", "-a", "https://a\nb"} {
		if err := checkWebURL(u); err == nil {
			t.Errorf("accepted %q", u)
		}
	}
}

// openBrowser runs the platform's URL handler, reports that it failed, and never runs it for other URLs.
func TestOpenBrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix shell tools")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	handler := func(exit string) {
		for _, name := range []string{"open", "xdg-open"} {
			script := "#!/bin/sh\necho \"$1\" >> '" + log + "'\nexit " + exit + "\n"
			if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	handler("0")
	t.Setenv("PATH", dir)
	if err := openBrowser(t.Context(), "https://pages.test/a"); err != nil {
		t.Fatal(err)
	}
	if err := openBrowser(t.Context(), "file:///etc/passwd"); err == nil {
		t.Fatal("opened a file")
	}
	handler("3")
	if err := openBrowser(t.Context(), "https://pages.test/b"); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("failing handler: %v", err)
	}
	if b, err := os.ReadFile(log); err != nil || string(b) != "https://pages.test/a\nhttps://pages.test/b\n" {
		t.Fatalf("%v\n%s", err, b)
	}
	t.Setenv("PATH", t.TempDir())
	if err := openBrowser(t.Context(), "https://pages.test"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing handler: %v", err)
	}
}

// A handler that runs until the browser is closed counts as opened, and leaves no zombie.
func TestStartBrowserInForeground(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix shell tools")
	}
	cmd := exec.CommandContext(context.Background(), "sleep", "1")
	start := time.Now()
	if err := startBrowser(cmd, 10*time.Millisecond); err != nil || time.Since(start) > 900*time.Millisecond {
		t.Fatalf("%v after %s", err, time.Since(start))
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(cmd.Process.Signal(os.Interrupt), os.ErrProcessDone) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("not reaped")
		}
	}
}
