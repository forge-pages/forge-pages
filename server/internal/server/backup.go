package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// A snapshot is a directory with the data dir's layout minus staging/: forge-pages.db,
// deployments/<id>/ for every deployment row and, if the server has any, the ACME accounts,
// certificates and private keys in tls/. Backup writes one; Restore puts one back.

// Backup writes a consistent snapshot into dir: forge-pages.db (VACUUM INTO), deployments/ and tls/.
// It is safe to run while the server is running.
func Backup(ctx context.Context, cfg *config.Server, dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	target := sitestore.New(dir)
	for _, path := range []string{target.DatabasePath(), target.DeploymentsDir(), target.TLSDir()} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("%s already exists", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	tmp, err := os.MkdirTemp(dir, ".forge-pages-backup-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	staged := sitestore.New(tmp)
	live := sitestore.New(cfg.DataDir)
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	// The immediate transaction blocks deployment and GC writes across processes.
	// In WAL mode VACUUM INTO can read the same frozen state on another connection.
	return st.Tx(ctx, func(q *db.Queries) error {
		if err := st.Backup(ctx, staged.DatabasePath()); err != nil {
			return fmt.Errorf("snapshotting database: %w", err)
		}
		ids, err := q.ListDeploymentIDs(ctx)
		if err != nil {
			return err
		}
		if err := copyDeployments(live, staged, ids); err != nil {
			return err
		}
		tlsState, err := snapshotTLS(ctx, live)
		if err != nil {
			return fmt.Errorf("copying TLS state: %w", err)
		}
		if err := tlsState.write(staged.TLSDir()); err != nil {
			return fmt.Errorf("copying TLS state: %w", err)
		}
		return publishSnapshot(staged, target, len(tlsState) > 0)
	})
}

// publishSnapshot moves a complete snapshot to its destination, the database last. It removes what
// it moved on error.
func publishSnapshot(staged, target *sitestore.Store, withTLS bool) error {
	if err := os.Rename(staged.DeploymentsDir(), target.DeploymentsDir()); err != nil {
		return err
	}
	var err error
	if withTLS {
		err = os.Rename(staged.TLSDir(), target.TLSDir())
	}
	if err == nil {
		err = os.Rename(staged.DatabasePath(), target.DatabasePath())
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(target.DeploymentsDir()), os.RemoveAll(target.TLSDir()))
	}
	return nil
}

// SnapshotInfo describes a valid snapshot.
type SnapshotInfo struct {
	Dir           string
	SchemaVersion int // the newest migration applied to its database
	Deployments   int
	Certificates  int // 0 for snapshots from before managed TLS
}

func (i SnapshotInfo) String() string {
	return fmt.Sprintf("schema version %d, %d deployments, %d certificates", i.SchemaVersion, i.Deployments, i.Certificates)
}

// CheckSnapshot validates a snapshot without writing anything: the database opens as SQLite,
// passes a quick integrity check, has the migrations table and no migration newer than this
// binary knows, deployments/ holds a directory for every deployment row, and tls/, if present, holds
// only regular files with a matching key for every certificate.
func CheckSnapshot(ctx context.Context, dir string) (SnapshotInfo, error) {
	info := SnapshotInfo{Dir: dir}
	snap := sitestore.New(dir)
	invalid := func(format string, args ...any) (SnapshotInfo, error) {
		return info, fmt.Errorf("snapshot %s is invalid: %s", dir, fmt.Sprintf(format, args...))
	}
	if fi, err := os.Stat(snap.DatabasePath()); err != nil || !fi.Mode().IsRegular() {
		return invalid("%s is missing or not a regular file", store.FileName)
	}
	if fi, err := os.Stat(snap.DeploymentsDir()); err != nil || !fi.IsDir() {
		return invalid("deployments/ is missing or not a directory")
	}
	// immutable=1: no locks, no -wal/-shm files, nothing written next to the snapshot.
	sqldb, err := sql.Open("sqlite", "file:"+snap.DatabasePath()+"?mode=ro&immutable=1")
	if err != nil {
		return invalid("%v", err)
	}
	defer sqldb.Close()
	var check string
	if err := sqldb.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&check); err != nil {
		return invalid("%s is not a readable SQLite database: %v", store.FileName, err)
	}
	if check != "ok" {
		return invalid("%s failed the integrity check: %s", store.FileName, check)
	}
	var version sql.NullInt64
	if err := sqldb.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		return invalid("%s has no schema_migrations table: %v", store.FileName, err)
	}
	latest, err := store.LatestMigration()
	if err != nil {
		return info, err
	}
	switch {
	case !version.Valid:
		return invalid("%s has no migrations applied", store.FileName)
	case int(version.Int64) > latest:
		return invalid("its schema version %d is newer than this server's (%d); restore it with a newer release", version.Int64, latest)
	}
	info.SchemaVersion = int(version.Int64)
	ids, err := db.New(sqldb).ListDeploymentIDs(ctx)
	if err != nil {
		return invalid("reading deployments: %v", err)
	}
	for _, id := range ids {
		if fi, err := os.Stat(snap.Dir(id)); err != nil || !fi.IsDir() {
			return invalid("deployments/%d is missing", id)
		}
	}
	info.Deployments = len(ids)
	tlsState, err := readTLS(snap.TLSDir())
	if err != nil {
		return invalid("%v", err)
	}
	certificates, broken := tlsState.check()
	if len(broken) > 0 {
		dir := slices.Sorted(maps.Keys(broken))[0]
		return invalid("tls/%s: %v", dir, broken[dir])
	}
	info.Certificates = certificates
	return info, nil
}

// Restore replaces the data dir's database, deployments and TLS state with a snapshot, and clears
// staging/. A snapshot without tls/ leaves the data dir without one, so keys of the previous
// installation never outlive it and the server requests new certificates.
// The server must be stopped. The snapshot is validated first and left untouched; the restored
// files are copies owned by the current user.
func Restore(ctx context.Context, cfg *config.Server, dir string) (SnapshotInfo, error) {
	info, err := CheckSnapshot(ctx, dir)
	if err != nil {
		return info, err
	}
	snap, live := sitestore.New(dir), sitestore.New(cfg.DataDir)
	if err := os.MkdirAll(live.Root(), 0o750); err != nil {
		return info, err
	}
	// Copy into the data dir first, so the swap below is renames on one file system.
	tmp, err := os.MkdirTemp(live.Root(), ".forge-pages-restore-")
	if err != nil {
		return info, err
	}
	keepTemporary := false
	defer func() {
		if !keepTemporary {
			_ = os.RemoveAll(tmp)
		}
	}()
	staged := sitestore.New(tmp)
	if err := copyFile(snap.DatabasePath(), staged.DatabasePath()); err != nil {
		return info, fmt.Errorf("copying the database: %w", err)
	}
	ids, err := snap.DeploymentIDs()
	if err != nil {
		return info, err
	}
	if err := copyDeployments(snap, staged, ids); err != nil {
		return info, err
	}
	if err := os.Mkdir(staged.StagingDir(), 0o750); err != nil {
		return info, err
	}
	tlsState, err := readTLS(snap.TLSDir())
	if err != nil {
		return info, err
	}
	if err := tlsState.write(staged.TLSDir()); err != nil {
		return info, fmt.Errorf("copying TLS state: %w", err)
	}

	unlock, err := live.LockTLS(ctx, true)
	if err != nil {
		return info, err
	}
	defer unlock()
	keepTemporary, err = installSnapshot(live, staged, os.Rename)
	return info, err
}

// installSnapshot moves the current state aside before installing the staged snapshot. It rolls
// back completed moves on error and reports whether the temporary directory holds originals that
// could not be put back.
func installSnapshot(live, staged *sitestore.Store, rename func(string, string) error) (keepTemporary bool, err error) {
	originals := filepath.Join(staged.Root(), "originals")
	if err := os.Mkdir(originals, 0o750); err != nil {
		return false, err
	}
	type move struct{ from, to string }
	var moves []move
	database := live.DatabasePath()
	// Park the WAL and SHM with the original database. The snapshot database has neither.
	for _, path := range []string{live.DeploymentsDir(), live.StagingDir(), live.TLSDir(), database, database + "-wal", database + "-shm"} {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return false, err
		}
		moves = append(moves, move{from: path, to: filepath.Join(originals, filepath.Base(path))})
	}
	moves = append(moves,
		move{from: staged.DeploymentsDir(), to: live.DeploymentsDir()},
		move{from: staged.StagingDir(), to: live.StagingDir()},
	)
	if _, err := os.Lstat(staged.TLSDir()); err == nil {
		moves = append(moves, move{from: staged.TLSDir(), to: live.TLSDir()})
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	// The database goes last, so a restore that is cut short never pairs it with missing files.
	moves = append(moves, move{from: staged.DatabasePath(), to: database})
	for i, m := range moves {
		if err := rename(m.from, m.to); err != nil {
			var rollbackErrors []error
			for j := i - 1; j >= 0; j-- {
				completed := moves[j]
				if err := rename(completed.to, completed.from); err != nil {
					rollbackErrors = append(rollbackErrors, err)
				}
			}
			if len(rollbackErrors) > 0 {
				return true, errors.Join(err, fmt.Errorf("restore rollback failed, original files remain at %s: %w", originals, errors.Join(rollbackErrors...)))
			}
			return false, err
		}
	}
	return false, nil
}

// copyDeployments copies the given deployments' directories from one layout to another.
func copyDeployments(from, to *sitestore.Store, ids []int64) error {
	if err := os.Mkdir(to.DeploymentsDir(), 0o750); err != nil {
		return err
	}
	for _, id := range ids {
		if err := copyTree(from.Dir(id), to.Dir(id)); err != nil {
			return fmt.Errorf("copying deployment %d: %w", id, err)
		}
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G122: data dirs and snapshots are the operator's own; deployments never contain links
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
