// Package download saves files of a deployment to disk. The deployer chose their names and contents.
package download

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

// Exists is the error code when there is a file already and it may not be replaced.
const Exists = "file_exists"

// Target is where to save file, a path in a deployment: at to, or under its own name if to is a folder.
func Target(file, to string) (string, error) {
	if info, err := os.Stat(to); err != nil || !info.IsDir() {
		return to, nil //nolint:nilerr // a new file; Save reports what is wrong with it
	}
	name := path.Base(file)
	// What is a name on the server can be a path, a drive or a device here.
	if name == "." || name != filepath.Base(name) || !filepath.IsLocal(name) {
		return "", apierr.New("unusable_name", "%q can't be a file name on this computer", name)
	}
	return filepath.Join(to, name), nil
}

// Save writes what open returns to the file dst and returns its size. dst only ever holds a complete
// file: a failed download leaves it as it was. An existing file is replaced only with overwrite.
func Save(dst string, overwrite bool, open func() (io.ReadCloser, error)) (size int64, err error) {
	mode, err := writable(dst, overwrite)
	if err != nil {
		return 0, err
	}
	src, err := open()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	// Renaming would replace a link itself.
	if target, err := filepath.EvalSymlinks(dst); err == nil {
		dst = target
	}
	// Not CreateTemp: it makes files that only the owner can read.
	part := filepath.Join(filepath.Dir(dst), ".forge-pages-"+rand.Text()+".part")
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // An ordinary file of the user; umask applies.
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(part)
		}
	}()
	if size, err = io.Copy(f, src); err != nil {
		return 0, err
	}
	if mode != 0 {
		if err = f.Chmod(mode); err != nil {
			return 0, err
		}
	}
	if err = f.Close(); err != nil {
		return 0, err
	}
	// It may have appeared during the download.
	if _, err = writable(dst, overwrite); err != nil {
		return 0, err
	}
	if err = os.Rename(part, dst); err != nil {
		return 0, err
	}
	return size, nil
}

// writable checks that dst can be saved to, and returns the permissions of the file it replaces.
func writable(dst string, overwrite bool) (fs.FileMode, error) {
	info, err := os.Stat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(dst); err == nil {
			return 0, apierr.New("not_a_file", "%q is a link to a file that doesn't exist", dst)
		}
		return 0, nil
	}
	switch {
	case err != nil:
		return 0, err
	case !info.Mode().IsRegular():
		return 0, apierr.New("not_a_file", "%q exists and isn't a regular file", dst)
	case !overwrite:
		return 0, apierr.New(Exists, "%q already exists", dst)
	}
	return info.Mode().Perm(), nil
}
