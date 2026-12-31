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
// file (a new one is empty for the moment between claiming its name and moving it there): a failed
// download leaves it as it was. An existing file is replaced only with overwrite.
func Save(dst string, overwrite bool, open func() (io.ReadCloser, error)) (size int64, err error) {
	mode, replaces, err := writable(dst, overwrite)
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
	// A new file gets the usual permissions, so not CreateTemp. One that replaces another may hold what
	// only the owner may read, so it is private until it is complete.
	perm := fs.FileMode(0o644)
	if replaces {
		perm = 0o600
	}
	part := filepath.Join(filepath.Dir(dst), ".forge-pages-"+rand.Text()+".part")
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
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
	if replaces {
		if err = f.Chmod(mode); err != nil {
			return 0, err
		}
	}
	if err = f.Close(); err != nil {
		return 0, err
	}
	// dst may have appeared or changed during the download.
	if overwrite {
		_, _, err = writable(dst, true)
	} else {
		err = claim(dst)
	}
	if err != nil {
		return 0, err
	}
	if err = os.Rename(part, dst); err != nil {
		if !overwrite {
			_ = os.Remove(dst) // the claim
		}
		return 0, err
	}
	return size, nil
}

// claim creates dst, or fails if it exists. Renaming alone would replace a file that another program
// just created. Hard links would do too, but not every filesystem has them.
func claim(dst string) error {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return exists(dst)
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func exists(dst string) error { return apierr.New(Exists, "%q already exists", dst) }

// writable checks that dst can be saved to, and returns whether that replaces a file, and its permissions.
func writable(dst string, overwrite bool) (mode fs.FileMode, replaces bool, err error) {
	info, err := os.Stat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(dst); err == nil {
			return 0, false, apierr.New("not_a_file", "%q is a link to a file that doesn't exist", dst)
		}
		return 0, false, nil
	}
	switch {
	case err != nil:
		return 0, false, err
	case !info.Mode().IsRegular():
		return 0, false, apierr.New("not_a_file", "%q exists and isn't a regular file", dst)
	case !overwrite:
		return 0, false, exists(dst)
	}
	return info.Mode().Perm(), true, nil
}
