// Package sitestore owns the on-disk layout of a data dir (ADR-0005):
//
//	<dir>/forge-pages.db      the SQLite database (store.FileName)
//	<dir>/deployments/<id>/   the extracted files of one deployment
//	<dir>/staging/            uploads while they are extracted
//
// Backups use the same layout without staging/.
package sitestore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/store"
)

const (
	deploymentsDir = "deployments"
	stagingDir     = "staging"
)

// Store is a data dir.
type Store struct {
	root string
	// staging is held shared by uploads while their staging directories are in use, and
	// exclusively by the sweep that removes abandoned ones.
	staging sync.RWMutex
}

// New returns the store rooted at dir. It doesn't touch the disk.
func New(dir string) *Store { return &Store{root: dir} }

// Root is the data dir.
func (s *Store) Root() string { return s.root }

// DatabasePath is the SQLite database file.
func (s *Store) DatabasePath() string { return filepath.Join(s.root, store.FileName) }

// DeploymentsDir holds one directory per deployment.
func (s *Store) DeploymentsDir() string { return filepath.Join(s.root, deploymentsDir) }

// StagingDir holds uploads while they are extracted.
func (s *Store) StagingDir() string { return filepath.Join(s.root, stagingDir) }

// Dir is the directory of a deployment's files.
func (s *Store) Dir(id int64) string {
	return filepath.Join(s.DeploymentsDir(), strconv.FormatInt(id, 10))
}

// Init creates the data dir and its subdirectories.
func (s *Store) Init() error {
	for _, d := range []string{s.root, s.DeploymentsDir(), s.StagingDir()} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return fmt.Errorf("creating data dir: %w", err)
		}
	}
	return nil
}

// Free reports whether no directory exists for a deployment ID yet. Older versions may have
// left orphan directories behind, so reserved IDs are checked before use.
func (s *Store) Free(id int64) (bool, error) {
	_, err := os.Lstat(s.Dir(id))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return false, err
}

// Remove deletes deployment directories. Missing ones are ignored.
func (s *Store) Remove(ids ...int64) error {
	var errs []error
	for _, id := range ids {
		if err := os.RemoveAll(s.Dir(id)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DeploymentIDs lists the deployments that have a directory.
func (s *Store) DeploymentIDs() ([]int64, error) {
	entries, err := os.ReadDir(s.DeploymentsDir())
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, e := range entries {
		if id, err := strconv.ParseInt(e.Name(), 10, 64); err == nil && e.IsDir() {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Upload is a staging directory an upload is extracted into.
type Upload struct {
	Dir string
	s   *Store
}

// Stage creates a staging directory. Close it when done; Publish moves it into place.
func (s *Store) Stage() (*Upload, error) {
	s.staging.RLock()
	if err := os.MkdirAll(s.StagingDir(), 0o750); err != nil {
		s.staging.RUnlock()
		return nil, err
	}
	dir, err := os.MkdirTemp(s.StagingDir(), "upload-")
	if err != nil {
		s.staging.RUnlock()
		return nil, err
	}
	return &Upload{Dir: dir, s: s}, nil
}

// Publish moves the upload into place as deployment id.
func (u *Upload) Publish(id int64) error {
	if err := os.MkdirAll(u.s.DeploymentsDir(), 0o750); err != nil {
		return err
	}
	return os.Rename(u.Dir, u.s.Dir(id))
}

// Close removes the staging directory if it wasn't published.
func (u *Upload) Close() {
	_ = os.RemoveAll(u.Dir)
	u.s.staging.RUnlock()
}

// SweepStaging removes staging directories last modified before cutoff. It skips the sweep while
// uploads are in progress.
func (s *Store) SweepStaging(cutoff time.Time) error {
	if !s.staging.TryLock() {
		return nil
	}
	defer s.staging.Unlock()
	entries, _ := os.ReadDir(s.StagingDir())
	var errs []error
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			if err := os.RemoveAll(filepath.Join(s.StagingDir(), e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// ClearStaging removes everything under staging/ (restores; the server must be stopped).
func (s *Store) ClearStaging() error {
	if err := os.RemoveAll(s.StagingDir()); err != nil {
		return err
	}
	return os.MkdirAll(s.StagingDir(), 0o750)
}
