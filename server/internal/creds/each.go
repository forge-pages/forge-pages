package creds

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/server/internal/forge"
)

// Identities are an account's usable identities on one forge.
type Identities struct {
	Forge forge.Forge
	Creds []Cred
	// Unusable explains identities that couldn't be used (no or expired token). Nil if all were.
	Unusable error
}

// Identities returns the account's usable identities on a forge. It fails when the forge isn't
// configured or no identity is usable (ErrNoForgeIdentity when none is linked).
func (s *Service) Identities(ctx context.Context, accountID int64, host string) (Identities, error) {
	f, err := s.Forge(host)
	if err != nil {
		return Identities{}, err
	}
	creds, credErr := s.ForgeTokens(ctx, accountID, f.Host())
	if len(creds) == 0 {
		return Identities{}, credErr
	}
	return Identities{Forge: f, Creds: creds, Unusable: credErr}, nil
}

// Deny is the error for a check none of the identities passed: an identity that couldn't be
// asked might have passed, so its problem explains the failure better than denied.
func (ids Identities) Deny(denied error) error {
	if ids.Unusable != nil {
		return ids.Unusable
	}
	return denied
}

// MaxLookups is how many questions one request asks the forges at a time.
const MaxLookups = 10

// Concurrently calls fn(i) for every hosts[i], at most MaxLookups at a time, and waits for all of them.
// fn asks that forge something as the account. Expired tokens are refreshed up front: otherwise the
// calls would each do it, and a refresh token works once.
func (s *Service) Concurrently(ctx context.Context, accountID int64, hosts []string, fn func(i int)) {
	for _, host := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		_, _ = s.ForgeTokens(ctx, accountID, host) // fn finds out about problems itself
	}
	var g errgroup.Group
	g.SetLimit(MaxLookups)
	for i := range hosts {
		g.Go(func() error {
			fn(i)
			return nil
		})
	}
	_ = g.Wait()
}

// RepoLookup is a repository as the account's identities see it.
type RepoLookup struct {
	// Repo is the copy with the most permission; Found is false if no identity can see it.
	Repo  forge.Repo
	Found bool
	// Err explains identities that couldn't be asked: no usable token, a token the forge
	// rejected, or a forge error. The best permission of the others is still reported.
	Err error
}

// BestRepo looks a repository up with each of the account's identities on the forge and keeps
// the copy with the most permission. lookup returns forge.ErrNotFound for an identity that can't
// see it.
func (s *Service) BestRepo(ctx context.Context, accountID int64, host string,
	lookup func(ctx context.Context, f forge.Forge, token string) (forge.Repo, error),
) (RepoLookup, error) {
	ids, err := s.Identities(ctx, accountID, host)
	if err != nil {
		return RepoLookup{}, err
	}
	var res RepoLookup
	var firstErr error
	for _, c := range ids.Creds {
		repo, err := lookup(ctx, ids.Forge, c.Token)
		switch {
		case errors.Is(err, forge.ErrNotFound):
		case errors.Is(err, forge.ErrUnauthorized):
			if firstErr == nil {
				firstErr = apierr.Unauthorized("forge_token_invalid", "%s rejected the stored token for %s", host, c.User.Username).
					WithHint("Log in again with: git pages login --forge %s", host)
			}
		case err != nil:
			if firstErr == nil {
				firstErr = s.repoLookupError(host, err)
			}
		case !res.Found || repo.Permission > res.Repo.Permission:
			res.Repo, res.Found = repo, true
		}
	}
	res.Err = firstErr
	if res.Err == nil {
		res.Err = ids.Unusable
	}
	return res, nil
}

func (s *Service) repoLookupError(host string, err error) *apierr.Error {
	// URLs and response bodies can both contain private repository paths.
	log := s.Log.With("forge", host)
	if response, ok := errors.AsType[*forge.HTTPError](err); ok {
		log = log.With("status", response.StatusCode)
	} else if request, ok := errors.AsType[*url.Error](err); ok {
		log = log.With("transport_error", true, "timeout", request.Timeout())
	}
	log.Warn("repository lookup failed")
	return apierr.BadGateway("forge_error", "repository lookup failed")
}

// NamespaceCheck is whether the account's identities own/administer a namespace.
type NamespaceCheck struct {
	// Namespace as the forge returned it; Found is false if no identity can see it.
	Namespace forge.Namespace
	Found     bool
	// Admins are the identities that own/administer it.
	Admins []int64
	// Unusable explains identities that couldn't be asked; one of them might be an admin.
	Unusable error
}

// NamespaceAdmins finds a namespace with each of the account's identities on the forge and checks
// which of them own/administer it. lookup returns the namespace as one identity sees it
// (forge.ErrNotFound if it can't). A forge error ends the check. ref names it in messages.
// HasNamespaceAdmin instead keeps asking the other identities and fails only if none is an admin.
func (s *Service) NamespaceAdmins(ctx context.Context, accountID int64, host, ref string,
	lookup func(ctx context.Context, f forge.Forge, token string) (forge.Namespace, error),
) (NamespaceCheck, error) {
	return s.namespaceAdmins(ctx, accountID, host, ref, lookup, false)
}

// HasNamespaceAdmin reports whether any identity administers a known namespace.
func (s *Service) HasNamespaceAdmin(ctx context.Context, accountID int64, host, ref string, ns forge.Namespace) (bool, error) {
	check, err := s.namespaceAdmins(ctx, accountID, host, ref, func(context.Context, forge.Forge, string) (forge.Namespace, error) {
		return ns, nil
	}, true)
	if err != nil {
		return false, err
	}
	if len(check.Admins) > 0 {
		return true, nil
	}
	return false, check.Unusable
}

func (s *Service) namespaceAdmins(ctx context.Context, accountID int64, host, ref string,
	lookup func(ctx context.Context, f forge.Forge, token string) (forge.Namespace, error), firstOnly bool,
) (NamespaceCheck, error) {
	ids, err := s.Identities(ctx, accountID, host)
	if err != nil {
		return NamespaceCheck{}, err
	}
	res := NamespaceCheck{Unusable: ids.Unusable}
	// When one admin is enough, an identity the forge refuses doesn't stop the others from
	// answering; its error only counts if none of them is an admin.
	var failed error
	for _, c := range ids.Creds {
		ns, err := lookup(ctx, ids.Forge, c.Token)
		if errors.Is(err, forge.ErrNotFound) {
			continue
		}
		if err != nil {
			err = apierr.BadGateway("forge_error", "looking up %s failed: %v", ref, err)
			if firstOnly {
				failed = cmp.Or(failed, err)
				continue
			}
			return res, err
		}
		res.Namespace, res.Found = ns, true
		admin, err := ids.Forge.IsNamespaceAdmin(ctx, c.Token, c.User, ns)
		if err != nil {
			err = apierr.BadGateway("forge_error", "checking your role in %s failed: %v", ref, err)
			if firstOnly {
				failed = cmp.Or(failed, err)
				continue
			}
			return res, err
		}
		if admin {
			res.Admins = append(res.Admins, c.IdentityID)
			if firstOnly {
				return res, nil
			}
		}
	}
	return res, failed
}
