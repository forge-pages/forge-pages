package download

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

func opens(r io.Reader) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(r), nil }
}

func write(t *testing.T, file, content string) string {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// wantFiles checks the only files in dir and their contents: nothing partial may stay.
func wantFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok {
			t.Errorf("unexpected %q", e.Name())
		}
	}
	for name, content := range want {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != content {
			t.Errorf("%s holds %q (%v), want %q", name, b, err, content)
		}
	}
}

func code(err error) string {
	if e, ok := apierr.As(err); ok {
		return e.Code
	}
	return ""
}

func TestTarget(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ file, to, want string }{
		{"guides/a.pdf", dir, filepath.Join(dir, "a.pdf")},
		{"../../../a.pdf", dir, filepath.Join(dir, "a.pdf")},
		{"a.pdf", filepath.Join(dir, "b.pdf"), filepath.Join(dir, "b.pdf")},
	} {
		if got, err := Target(c.file, c.to); err != nil || got != c.want {
			t.Errorf("Target(%q, %q) = %q, %v", c.file, c.to, got, err)
		}
	}
	unusable := []string{"..", ".", "", "/", "a/.."}
	if runtime.GOOS == "windows" {
		unusable = append(unusable, `..\..\evil.exe`, `C:evil.exe`, "NUL")
	}
	for _, file := range unusable {
		if got, err := Target(file, dir); code(err) != "unusable_name" {
			t.Errorf("Target(%q) = %q, %v", file, got, err)
		}
	}
}

func TestSave(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "a.txt")
	if n, err := Save(dst, false, opens(strings.NewReader("one"))); err != nil || n != 3 {
		t.Fatalf("%d, %v", n, err)
	}
	wantFiles(t, dir, map[string]string{"a.txt": "one"})

	unused := func() (io.ReadCloser, error) { t.Error("downloaded a file that can't be saved"); return nil, io.EOF }
	if _, err := Save(dst, false, unused); code(err) != Exists {
		t.Fatalf("existing file: %v", err)
	}
	if _, err := Save(dir, true, unused); code(err) != "not_a_file" {
		t.Fatalf("folder: %v", err)
	}
	if _, err := Save(filepath.Join(dir, "missing", "a.txt"), false, opens(strings.NewReader(""))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := Save(dst, true, opens(strings.NewReader("two"))); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, map[string]string{"a.txt": "two"})
}

func TestSaveFailures(t *testing.T) {
	dir := t.TempDir()
	broken := errors.New("broken")
	cut := func() io.Reader { return io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken)) }
	if _, err := Save(filepath.Join(dir, "a.txt"), false, opens(cut())); !errors.Is(err, broken) {
		t.Fatalf("%v", err)
	}
	wantFiles(t, dir, nil)

	dst := write(t, filepath.Join(dir, "a.txt"), "old")
	if _, err := Save(dst, true, opens(cut())); !errors.Is(err, broken) {
		t.Fatalf("%v", err)
	}
	if _, err := Save(dst, true, func() (io.ReadCloser, error) { return nil, broken }); !errors.Is(err, broken) {
		t.Fatalf("%v", err)
	}
	wantFiles(t, dir, map[string]string{"a.txt": "old"})

	// A file that appears during the download survives too.
	other := filepath.Join(dir, "b.txt")
	appears := func() (io.ReadCloser, error) {
		write(t, other, "mine")
		return io.NopCloser(strings.NewReader("x")), nil
	}
	if _, err := Save(other, false, appears); code(err) != Exists {
		t.Fatalf("%v", err)
	}
	wantFiles(t, dir, map[string]string{"a.txt": "old", "b.txt": "mine"})
}

// Only one of several saves to the same new name wins, and the others say so.
func TestSaveSimultaneously(t *testing.T) {
	for range 50 {
		dir := t.TempDir()
		dst := filepath.Join(dir, "a.txt")
		contents := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
		errs := make([]error, len(contents))
		var ready, done sync.WaitGroup
		ready.Add(len(contents))
		for i, content := range contents {
			done.Go(func() {
				_, errs[i] = Save(dst, false, func() (io.ReadCloser, error) {
					ready.Done()
					ready.Wait() // all have found the name free
					return io.NopCloser(strings.NewReader(content)), nil
				})
			})
		}
		done.Wait()
		winners := []string{}
		for i, err := range errs {
			if err == nil {
				winners = append(winners, contents[i])
			} else if code(err) != Exists {
				t.Fatal(err)
			}
		}
		if len(winners) != 1 {
			t.Fatalf("%q were all saved", winners)
		}
		wantFiles(t, dir, map[string]string{"a.txt": winners[0]})
	}
}

// The new contents are as private as the file they replace, from the first byte on.
func TestSaveKeepsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs permissions")
	}
	for _, mode := range []os.FileMode{0o600, 0o400, 0} {
		dir := t.TempDir()
		dst := write(t, filepath.Join(dir, "a.txt"), "old")
		if err := os.Chmod(dst, mode); err != nil {
			t.Fatal(err)
		}
		looked := false
		look := readerFunc(func([]byte) (int, error) {
			parts, _ := filepath.Glob(filepath.Join(dir, ".forge-pages-*.part"))
			for _, part := range parts {
				info, err := os.Stat(part)
				if err != nil || info.Mode().Perm()&0o077 != 0 {
					t.Errorf("replacing %v: partial file %v, %v", mode, info.Mode(), err)
				}
				looked = true
			}
			return 0, io.EOF
		})
		if _, err := Save(dst, true, opens(io.MultiReader(strings.NewReader("new"), look))); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(dst); err != nil || info.Mode().Perm() != mode {
			t.Errorf("replacing %v: %v, %v", mode, info.Mode(), err)
		}
		if !looked {
			t.Error("saw no partial file")
		}
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestSaveKeepsLinksAndPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs links and permissions")
	}
	dir := t.TempDir()
	real := write(t, filepath.Join(dir, "real.txt"), "old")
	if err := os.Chmod(real, 0o640); err != nil {
		t.Fatal(err)
	}
	link, dangling := filepath.Join(dir, "link.txt"), filepath.Join(dir, "dangling.txt")
	if err := errors.Join(os.Symlink("real.txt", link), os.Symlink("nowhere", dangling)); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(link, true, opens(strings.NewReader("new"))); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", info, err)
	}
	if info, err := os.Stat(real); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("permissions changed: %v %v", info, err)
	}
	if _, err := Save(dangling, true, opens(strings.NewReader("new"))); code(err) != "not_a_file" {
		t.Errorf("dangling link: %v", err)
	}
	if err := os.Remove(dangling); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, map[string]string{"real.txt": "new", "link.txt": "new"})
	if _, err := Save(os.DevNull, true, opens(strings.NewReader("new"))); code(err) != "not_a_file" {
		t.Errorf("device: %v", err)
	}
}
