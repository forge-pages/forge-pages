package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/projects"
	"github.com/forge-pages/forge-pages/server/internal/serve"
	"github.com/forge-pages/forge-pages/server/internal/store"
	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// DeletePreview removes a preview and its deployments. It reports whether it existed.
func (s *Service) DeletePreview(ctx context.Context, p db.Project, n int) (bool, error) {
	release, err := s.locks.acquire(ctx, repoKey{p.Forge, p.ForgeRepoID})
	if err != nil {
		return false, err
	}
	defer release()
	return s.deletePreview(ctx, p, n, nil)
}

func (s *Service) deletePreview(ctx context.Context, p db.Project, n int, expiresBefore *int64) (bool, error) {
	var ids []int64
	existed := false
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		pv, err := q.GetPreview(ctx, db.GetPreviewParams{ProjectID: p.ID, Number: int64(n)})
		if expiresBefore != nil && (store.IsNotFound(err) || err == nil && pv.UpdatedAt >= *expiresBefore) {
			return nil
		}
		if err == nil {
			existed = true
			if err := q.DeletePreview(ctx, pv.ID); err != nil {
				return err
			}
		} else if !store.IsNotFound(err) {
			return err
		}
		ds, err := q.ListEnvironmentDeployments(ctx, db.ListEnvironmentDeploymentsParams{ProjectID: p.ID, Environment: projects.EnvironmentName(n)})
		if err != nil {
			return err
		}
		for _, d := range ds {
			ids = append(ids, d.ID)
			if err := q.DeleteDeployment(ctx, d.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	s.removeDirs(ids)
	if existed {
		s.Log.Info("preview deleted", "project", p.Name, "preview", n)
	}
	return existed, nil
}

// DeleteProject deletes a project, its deployments, previews, domain and deploy tokens.
// Its name is released immediately.
func (s *Service) DeleteProject(ctx context.Context, p db.Project) error {
	release, err := s.locks.acquire(ctx, repoKey{p.Forge, p.ForgeRepoID})
	if err != nil {
		return err
	}
	defer release()
	var ids []int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		ds, err := q.ListProjectDeployments(ctx, p.ID)
		if err != nil {
			return err
		}
		for _, d := range ds {
			ids = append(ids, d.ID)
		}
		if err := q.DeleteRepoDeployTokens(ctx, db.DeleteRepoDeployTokensParams{Forge: p.Forge, ForgeRepoID: p.ForgeRepoID}); err != nil {
			return err
		}
		return q.DeleteProject(ctx, p.ID)
	})
	if err != nil {
		return err
	}
	s.removeDirs(ids)
	s.Log.Info("project deleted", "project", p.Name, "repo", p.Forge+"/"+p.RepoPath)
	return nil
}

func (s *Service) removeDirs(ids []int64) {
	for _, id := range ids {
		_ = os.RemoveAll(serve.DeploymentDir(s.Cfg.DataDir, id))
	}
}

// Rollback reactivates a retained production deployment: the given one, or the one before the active one.
func (s *Service) Rollback(ctx context.Context, p db.Project, deploymentID int64) (db.Deployment, error) {
	release, err := s.locks.acquire(ctx, repoKey{p.Forge, p.ForgeRepoID})
	if err != nil {
		return db.Deployment{}, err
	}
	defer release()
	var target db.Deployment
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		p, err := q.GetProject(ctx, p.ID)
		if err != nil {
			return err
		}
		ds, err := q.ListEnvironmentDeployments(ctx, db.ListEnvironmentDeploymentsParams{ProjectID: p.ID, Environment: "production"})
		if err != nil {
			return err
		}
		if deploymentID != 0 {
			for _, d := range ds {
				if d.ID == deploymentID {
					target = d
				}
			}
			if target.ID == 0 {
				return apierr.NotFound("deployment_not_found", "deployment %d is not a retained production deployment of %s", deploymentID, p.Name)
			}
		} else {
			// ds is newest first: pick the first one after the active deployment.
			seenActive := p.ActiveDeploymentID == nil
			for _, d := range ds {
				if seenActive {
					target = d
					break
				}
				if d.ID == *p.ActiveDeploymentID {
					seenActive = true
				}
			}
			if target.ID == 0 {
				return apierr.Conflict("nothing_to_roll_back", "%s has no earlier production deployment to roll back to", p.Name)
			}
		}
		if p.ActiveDeploymentID != nil && *p.ActiveDeploymentID == target.ID {
			return apierr.Conflict("already_active", "deployment %d is already active", target.ID)
		}
		if err := q.SetDeploymentStatus(ctx, db.SetDeploymentStatusParams{Status: "active", ID: target.ID}); err != nil {
			return err
		}
		if err := q.DeactivateOtherDeployments(ctx, db.DeactivateOtherDeploymentsParams{ProjectID: p.ID, Environment: "production", ID: target.ID}); err != nil {
			return err
		}
		target.Status = "active"
		return q.SetProjectActiveDeployment(ctx, db.SetProjectActiveDeploymentParams{ActiveDeploymentID: &target.ID, UpdatedAt: s.Now().Unix(), ID: p.ID})
	})
	if err == nil {
		s.Log.Info("rolled back", "project", p.Name, "deployment", target.ID)
	}
	return target, err
}

// GC runs one garbage-collection pass: preview TTL, production retention, stale staging and orphan directories.
func (s *Service) GC(ctx context.Context) {
	now := s.Now()
	// Preview TTL.
	expiresBefore := now.Add(-s.Cfg.Previews.TTL.D()).Unix()
	stale, err := s.Store.ListStalePreviews(ctx, expiresBefore)
	if err != nil {
		s.Log.Error("gc: listing stale previews", "err", err)
	}
	for _, pv := range stale {
		p, err := s.Store.GetProject(ctx, pv.ProjectID)
		if err != nil {
			continue
		}
		if deleted, err := s.deletePreview(ctx, p, int(pv.Number), &expiresBefore); err != nil {
			s.Log.Error("gc: deleting preview", "project", p.Name, "preview", pv.Number, "err", err)
		} else if deleted {
			s.Log.Info("gc: preview expired", "project", p.Name, "preview", pv.Number)
		}
	}
	// Production retention.
	if ps, err := s.Store.ListProjects(ctx); err == nil {
		for _, p := range ps {
			if err := s.PruneProduction(ctx, p.ID); err != nil {
				s.Log.Error("gc: pruning production", "project", p.Name, "err", err)
			}
		}
	}
	// Staging rows abandoned by crashed deploys.
	if err := s.Store.DeleteStaleStagingDeployments(ctx, now.Add(-time.Hour).Unix()); err != nil {
		s.Log.Error("gc: pruning abandoned staging records", "err", err)
	}
	s.sweep(ctx, now)
}

// sweep removes deployment directories without a database row, and old staging directories.
func (s *Service) sweep(ctx context.Context, now time.Time) {
	ids, err := s.Store.ListDeploymentIDs(ctx)
	if err != nil {
		s.Log.Error("gc: listing deployments", "err", err)
		return
	}
	known := make(map[int64]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	depDir := filepath.Join(s.Cfg.DataDir, "deployments")
	entries, _ := os.ReadDir(depDir)
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || known[id] {
			continue
		}
		if err := s.removeOrphan(ctx, id, filepath.Join(depDir, e.Name())); err != nil {
			s.Log.Error("gc: checking orphan deployment directory", "dir", e.Name(), "err", err)
		}
	}
	if !s.staging.TryLock() {
		return
	}
	defer s.staging.Unlock()
	stagingDir := filepath.Join(s.Cfg.DataDir, "staging")
	entries, _ = os.ReadDir(stagingDir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
			if err := os.RemoveAll(filepath.Join(stagingDir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.Log.Error("gc: removing staging directory", "dir", e.Name(), "err", err)
			}
		}
	}
}

// Recheck under the same SQLite write lock held while a deployment is moved into place.
func (s *Service) removeOrphan(ctx context.Context, id int64, path string) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		_, err := q.GetDeployment(ctx, id)
		if store.IsNotFound(err) {
			return os.RemoveAll(path)
		}
		return err
	})
}
