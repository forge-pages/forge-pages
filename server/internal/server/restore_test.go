package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/sitestore"
)

func TestInstallSnapshotRollback(t *testing.T) {
	for _, tt := range []struct {
		name         string
		failMove     int
		failRollback bool
	}{
		{name: "first deployment move", failMove: 1},
		{name: "original TLS state", failMove: 3},
		{name: "original database sidecar", failMove: 6},
		{name: "snapshot deployment move", failMove: 7},
		{name: "snapshot TLS state", failMove: 9},
		{name: "snapshot database move", failMove: 10},
		{name: "preserve originals after rollback error", failMove: 10, failRollback: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			live := sitestore.New(t.TempDir())
			staged := sitestore.New(filepath.Join(live.Root(), "restore"))
			for _, s := range []*sitestore.Store{live, staged} {
				if err := s.Init(); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(s.TLSDir(), 0o700); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{filepath.Join(s.TLSDir(), "key"), s.DatabasePath(), filepath.Join(s.DeploymentsDir(), "site"), filepath.Join(s.StagingDir(), "upload")} {
					if err := os.WriteFile(path, []byte(s.Root()), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, suffix := range []string{"-wal", "-shm"} {
				if err := os.WriteFile(live.DatabasePath()+suffix, []byte(live.Root()), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			originals := sitestore.New(filepath.Join(staged.Root(), "originals"))
			moveErr := errors.New("test rename failure")
			rollbackErr := errors.New("test rollback failure")
			moves := 0
			keep, err := installSnapshot(live, staged, func(from, to string) error {
				moves++
				if moves == tt.failMove {
					return moveErr
				}
				if tt.failRollback && from == originals.DeploymentsDir() {
					return rollbackErr
				}
				return os.Rename(from, to)
			})
			if !errors.Is(err, moveErr) || keep != tt.failRollback || errors.Is(err, rollbackErr) != tt.failRollback {
				t.Fatalf("installSnapshot = %v, %v", keep, err)
			}
			deployments := live.DeploymentsDir()
			if tt.failRollback {
				deployments = originals.DeploymentsDir()
			}
			for _, path := range []string{
				live.DatabasePath(), live.DatabasePath() + "-wal", live.DatabasePath() + "-shm",
				filepath.Join(deployments, "site"), filepath.Join(live.StagingDir(), "upload"),
				filepath.Join(live.TLSDir(), "key"),
			} {
				b, err := os.ReadFile(path)
				if err != nil || string(b) != live.Root() {
					t.Errorf("original %s = %q, %v", path, b, err)
				}
			}
		})
	}
}
