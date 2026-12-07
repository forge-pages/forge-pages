package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

type entry struct {
	name string
	typ  byte
	body string
	link string
}

func archive(t testing.TB, entries ...entry) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Size: int64(len(e.body)), Linkname: e.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

var lim = Limits{MaxExtractedSize: 1 << 20, MaxFiles: 10, MaxFileSize: 1 << 19, MaxPathLength: 100}

func TestExtractOK(t *testing.T) {
	dir := t.TempDir()
	st, err := Extract(bytes.NewReader(archive(t,
		entry{name: "./", typ: tar.TypeDir},
		entry{name: "./index.html", body: "<h1>hi</h1>"},
		entry{name: "assets/", typ: tar.TypeDir},
		entry{name: "assets/app.js", body: "x"},
		entry{name: "deep/a/b/c.txt", body: "c"},
	)), dir, lim)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 3 || st.Bytes != int64(len("<h1>hi</h1>")+2) {
		t.Fatalf("stats %+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "deep/a/b/c.txt")); string(b) != "c" {
		t.Fatal("missing nested file")
	}
}

func TestExtractRejects(t *testing.T) {
	cases := map[string][]entry{
		"dotdot":        {{name: "../evil", body: "x"}},
		"dotdot nested": {{name: "a/../../evil", body: "x"}},
		"absolute":      {{name: "/etc/passwd", body: "x"}},
		"symlink":       {{name: "link", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hardlink":      {{name: "link", typ: tar.TypeLink, link: "index.html"}},
		"device":        {{name: "dev", typ: tar.TypeChar}},
		"fifo":          {{name: "fifo", typ: tar.TypeFifo}},
		"backslash":     {{name: `a\..\..\evil`, body: "x"}},
		"long path":     {{name: strings.Repeat("a", 101), body: "x"}},
		"too many": func() []entry {
			var es []entry
			for i := 0; i < 11; i++ {
				es = append(es, entry{name: strings.Repeat("f", i+1), body: "x"})
			}
			return es
		}(),
		"file too large": {{name: "big", body: strings.Repeat("x", 1<<19+1)}},
		"total too large": {
			{name: "a", body: strings.Repeat("x", 1<<19)},
			{name: "b", body: strings.Repeat("x", 1<<19)},
			{name: "c", body: "x"},
		},
	}
	for name, es := range cases {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "site")
			_ = os.Mkdir(dir, 0o755)
			_, err := Extract(bytes.NewReader(archive(t, es...)), dir, lim)
			var ee *ExtractError
			if !errors.As(err, &ee) {
				t.Fatalf("expected ExtractError, got %v", err)
			}
			if wantLimit := strings.Contains(name, "too"); ee.TooLarge != wantLimit {
				t.Fatalf("%s: TooLarge = %v", ee.Code, ee.TooLarge)
			}
			if _, err := os.Stat(filepath.Join(parent, "evil")); err == nil {
				t.Fatal("file escaped the target directory")
			}
		})
	}
}

func TestExtractCountsDirectories(t *testing.T) {
	limit := lim
	limit.MaxFiles = 2
	for _, entries := range [][]entry{
		{{name: "a", typ: tar.TypeDir}, {name: "b", typ: tar.TypeDir}, {name: "c", typ: tar.TypeDir}},
		{{name: "a/b/index.html", body: "nested file"}},
	} {
		_, err := Extract(bytes.NewReader(archive(t, entries...)), t.TempDir(), limit)
		var ee *ExtractError
		if !errors.As(err, &ee) || ee.Code != "too_many_files" {
			t.Fatalf("expected the entry limit, got %v", err)
		}
	}
	if _, err := Extract(bytes.NewReader(archive(t, entry{name: "a", typ: tar.TypeDir}, entry{name: "a/index.html"})), t.TempDir(), limit); err != nil {
		t.Fatalf("a directory and one file fit the limit: %v", err)
	}
}

func TestExtractKeepsStreamErrors(t *testing.T) {
	cause := errors.New("connection reset")
	data := archive(t, entry{name: "index.html", body: strings.Repeat("x", 4096)})
	r := io.MultiReader(bytes.NewReader(data[:len(data)/2]), iotest.ErrReader(cause))
	_, err := Extract(r, t.TempDir(), lim)
	var ee *ExtractError
	if !errors.As(err, &ee) || ee.Code != "invalid_archive" || !errors.Is(err, cause) {
		t.Fatalf("want invalid_archive caused by the stream error, got %v", err)
	}
}

func TestExtractNotGzip(t *testing.T) {
	if _, err := Extract(strings.NewReader("plain"), t.TempDir(), lim); err == nil {
		t.Fatal("expected error")
	}
}

func TestExtractTruncated(t *testing.T) {
	a := archive(t, entry{name: "index.html", body: strings.Repeat("x", 5000)})
	if _, err := Extract(bytes.NewReader(a[:len(a)/2]), t.TempDir(), lim); err == nil {
		t.Fatal("expected error for truncated archive")
	}
}

func FuzzExtract(f *testing.F) {
	f.Add(archive(f, entry{name: "index.html", body: "hi"}))
	f.Add(archive(f, entry{name: "../x", body: "hi"}))
	f.Add(archive(f, entry{name: "a/b/", typ: tar.TypeDir}, entry{name: "a/b/c", body: "c"}))
	f.Fuzz(func(t *testing.T, data []byte) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "site")
		_ = os.Mkdir(dir, 0o755)
		_, _ = Extract(bytes.NewReader(data), dir, Limits{MaxExtractedSize: 1 << 20, MaxFiles: 100, MaxFileSize: 1 << 20, MaxPathLength: 1024})
		// Nothing may be written outside dir.
		entries, _ := os.ReadDir(parent)
		if len(entries) != 1 {
			t.Fatalf("extraction wrote outside the target: %v", entries)
		}
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Type()&os.ModeSymlink != 0 {
				t.Fatalf("symlink created: %s", p)
			}
			return nil
		})
	})
}

func FuzzCleanEntryName(f *testing.F) {
	for _, s := range []string{"a", "./a", "../a", "/a", "a/../b", "a//b", "C:/x", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		clean, err := CleanEntryName(s, 1024)
		if err != nil {
			return
		}
		if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
			t.Fatalf("CleanEntryName(%q) = %q escapes", s, clean)
		}
		if !filepath.IsLocal(filepath.FromSlash(clean)) && clean != "" {
			t.Fatalf("CleanEntryName(%q) = %q is not local", s, clean)
		}
	})
}

// Data after the end-of-archive marker is decompressed only up to a small bound.
func TestExtractTrailingData(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "index.html", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2})
	_, _ = tw.Write([]byte("hi"))
	_ = tw.Close()
	_, _ = gz.Write(make([]byte, 2<<20)) // compresses to a few KiB
	_ = gz.Close()
	_, err := Extract(bytes.NewReader(buf.Bytes()), t.TempDir(), lim)
	var ee *ExtractError
	if !errors.As(err, &ee) || ee.Code != "invalid_archive" {
		t.Fatalf("want invalid_archive, got %v", err)
	}
}
