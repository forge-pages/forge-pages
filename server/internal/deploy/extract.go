// Package deploy receives uploads, extracts them safely, and activates, retains and rolls back deployments.
package deploy

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits applied while extracting.
type Limits struct {
	MaxExtractedSize int64
	MaxFiles         int
	MaxFileSize      int64
	MaxPathLength    int
}

// ExtractError is a client-caused extraction failure.
type ExtractError struct {
	Code     string
	Msg      string
	TooLarge bool  // the archive exceeds a size or count limit
	Err      error // the stream error behind the failure, if any
}

func (e *ExtractError) Error() string { return e.Msg }
func (e *ExtractError) Unwrap() error { return e.Err }

func extractErr(code, format string, args ...any) error {
	return &ExtractError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

func limitErr(code, format string, args ...any) error {
	return &ExtractError{Code: code, Msg: fmt.Sprintf(format, args...), TooLarge: true}
}

// streamErr reports a failure to read or write the archive stream, keeping the cause so the HTTP
// layer can recognise an exceeded request body limit.
func streamErr(err error, format string, args ...any) error {
	return &ExtractError{Code: "invalid_archive", Msg: fmt.Sprintf(format, args...), Err: err}
}

// Stats describes an extracted archive.
type Stats struct {
	Files int
	Bytes int64
}

// CleanEntryName validates a tar entry name and returns it as a clean relative slash path.
// It rejects absolute paths, ".." components, backslashes, NUL bytes and empty names.
func CleanEntryName(name string, maxLen int) (string, error) {
	if maxLen > 0 && len(name) > maxLen {
		return "", extractErr("path_too_long", "archive entry name is longer than %d bytes", maxLen)
	}
	if strings.ContainsAny(name, "\x00\\") {
		return "", extractErr("invalid_path", "archive entry %q contains a NUL byte or backslash", name)
	}
	if strings.HasPrefix(name, "/") || (len(name) >= 2 && name[1] == ':') {
		return "", extractErr("invalid_path", "archive entry %q is an absolute path", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return "", extractErr("invalid_path", "archive entry %q contains '..'", name)
		}
	}
	clean := path.Clean(name)
	if clean == "." || clean == "" {
		return "", nil // the root itself
	}
	return clean, nil
}

// Extract reads a gzip-compressed tar stream into dir (which must exist and be empty),
// enforcing limits while streaming. Only regular files and directories are allowed.
func Extract(r io.Reader, dir string, lim Limits) (Stats, error) {
	var st Stats
	// Every write goes through root, which confines it to dir even if an entry name slipped past
	// CleanEntryName.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return st, err
	}
	defer root.Close()
	gz, err := gzip.NewReader(r)
	if err != nil {
		return st, streamErr(err, "archive is not gzip-compressed: %v", err)
	}
	defer gz.Close()
	// Bound the tar stream as well as file contents. The allowance covers headers,
	// extended names and padding, including records that archive/tar skips internally.
	const tarOverhead = 256 << 20
	budget := int64(math.MaxInt64)
	if lim.MaxExtractedSize > 0 && lim.MaxExtractedSize < math.MaxInt64-tarOverhead {
		budget = lim.MaxExtractedSize + tarOverhead + 1
	}
	stream := &io.LimitedReader{R: gz, N: budget}
	tr := tar.NewReader(stream)
	entries := archiveEntries{root: root, max: lim.MaxFiles, dirs: make(map[string]bool)}
	for {
		hdr, err := tr.Next()
		if stream.N == 0 {
			return st, limitErr("too_large", "decompressed tar exceeds the archive size limit")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return st, streamErr(err, "reading archive: %v", err)
		}
		name, err := CleanEntryName(hdr.Name, lim.MaxPathLength)
		if err != nil {
			return st, err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := entries.mkdir(name); err != nil {
				return st, err
			}
		case tar.TypeReg:
			if name == "" {
				return st, extractErr("invalid_path", "archive contains a file with an empty name")
			}
			if lim.MaxFileSize > 0 && hdr.Size > lim.MaxFileSize {
				return st, limitErr("file_too_large", "file %q is larger than %d bytes", name, lim.MaxFileSize)
			}
			if lim.MaxExtractedSize > 0 && hdr.Size > lim.MaxExtractedSize-st.Bytes {
				return st, limitErr("too_large", "extracted site is larger than %d bytes", lim.MaxExtractedSize)
			}
			if err := entries.add(); err != nil {
				return st, err
			}
			if err := entries.mkdir(path.Dir(name)); err != nil {
				return st, err
			}
			st.Files++
			n, err := writeFile(root, name, tr, hdr.Size)
			st.Bytes += n
			if stream.N == 0 {
				return st, limitErr("too_large", "decompressed tar exceeds the archive size limit")
			}
			if err != nil {
				return st, err
			}
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			return st, extractErr("invalid_entry", "archive entry %q is a link; links are not allowed", hdr.Name)
		default:
			return st, extractErr("invalid_entry", "archive entry %q has unsupported type %q", hdr.Name, string(hdr.Typeflag))
		}
	}
	// Drain trailing gzip data so a truncated stream is detected, but only a little: everything after
	// the end-of-archive marker is padding, and decompressing an unbounded tail would cost CPU.
	n, err := io.Copy(io.Discard, io.LimitReader(gz, maxTrailing+1))
	if err != nil {
		return st, streamErr(err, "reading archive: %v", err)
	}
	if n > maxTrailing {
		return st, extractErr("invalid_archive", "unexpected data after the end of the archive")
	}
	return st, nil
}

// maxTrailing is how much data may follow the tar end-of-archive marker (tar pads to 10 KiB records).
const maxTrailing = 1 << 20

type archiveEntries struct {
	root  *os.Root
	max   int
	count int
	dirs  map[string]bool
}

func (a *archiveEntries) add() error {
	if a.max > 0 && a.count >= a.max {
		return limitErr("too_many_files", "archive has more than %d files and directories", a.max)
	}
	a.count++
	return nil
}

func (a *archiveEntries) mkdir(name string) error {
	if name == "" || name == "." || a.dirs[name] {
		return nil
	}
	end := 0
	for segment := range strings.SplitSeq(name, "/") {
		end += len(segment)
		prefix := name[:end]
		end++ // slash before the next component
		if a.dirs[prefix] {
			continue
		}
		if err := a.add(); err != nil {
			return err
		}
		if err := a.root.Mkdir(filepath.FromSlash(prefix), 0o750); err != nil {
			return extractErr("invalid_archive", "creating directory %q: %v", prefix, err)
		}
		a.dirs[prefix] = true
	}
	return nil
}

// writeFile creates the file name (slash-separated) inside root from at most size bytes of r.
func writeFile(root *os.Root, name string, r io.Reader, size int64) (int64, error) {
	f, err := root.OpenFile(filepath.FromSlash(name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, extractErr("invalid_archive", "creating file: %v", err)
	}
	// Never trust the header size beyond what was checked: copy at most size bytes.
	n, err := io.Copy(f, io.LimitReader(r, size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, streamErr(err, "writing file: %v", err)
	}
	return n, nil
}
