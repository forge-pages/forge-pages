package tlsprovider

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
)

// LockFunc coordinates changes of the TLS directory with backups, see sitestore.Store.LockTLS.
type LockFunc func(ctx context.Context, exclusive bool) (unlock func(), err error)

// storeTimeout bounds a write including the wait for a backup.
const storeTimeout = 30 * time.Second

// storage keeps one environment's accounts, certificates and keys on disk. On top of CertMagic's
// file storage it
//
//   - holds the TLS lock during each write, so a backup never copies a file being replaced. A
//     certificate takes three writes; a backup that comes in between notices and tries again.
//   - finishes writes after a cancellation. Losing an issued certificate would cost an order.
//   - makes *.example.com and example.com take turns. Both have the ACME identifier example.com, and
//     CertMagic keeps one active challenge per identifier.
//   - limits the number of orders in progress, including renewals.
type storage struct {
	files  *certmagic.FileStorage
	lock   LockFunc
	orders chan struct{}

	mu      sync.Mutex
	ordered map[string]bool // order locks that hold a slot
}

var (
	_ certmagic.Storage   = (*storage)(nil)
	_ certmagic.TryLocker = (*storage)(nil)
)

func newStorage(dir string, lock LockFunc, orders int) *storage {
	return &storage{
		files: &certmagic.FileStorage{Path: dir}, lock: lock, orders: make(chan struct{}, orders), ordered: map[string]bool{},
	}
}

func (s *storage) write(ctx context.Context, f func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	unlock, err := s.lock(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	return f(ctx)
}

func (s *storage) Store(ctx context.Context, key string, value []byte) error {
	return s.write(ctx, func(ctx context.Context) error { return s.files.Store(ctx, key, value) })
}

func (s *storage) Delete(ctx context.Context, key string) error {
	return s.write(ctx, func(ctx context.Context) error { return s.files.Delete(ctx, key) })
}

func (s *storage) Load(ctx context.Context, key string) ([]byte, error) {
	return s.files.Load(ctx, key)
}

func (s *storage) Exists(ctx context.Context, key string) bool { return s.files.Exists(ctx, key) }

func (s *storage) List(ctx context.Context, prefix string, recursive bool) ([]string, error) {
	return s.files.List(ctx, prefix, recursive)
}

func (s *storage) Stat(ctx context.Context, key string) (certmagic.KeyInfo, error) {
	return s.files.Stat(ctx, key)
}

func (s *storage) String() string { return s.files.String() }

// CertMagic holds this lock while it orders and stores a certificate.
const orderLock = "issue_cert_"

// lockName maps the lock of a wildcard order to that of the name it is validated for.
func lockName(name string) string {
	if subject, ok := strings.CutPrefix(name, orderLock); ok {
		return orderLock + strings.TrimPrefix(subject, "*.")
	}
	return name
}

func (s *storage) Lock(ctx context.Context, name string) error {
	if err := s.files.Lock(ctx, lockName(name)); err != nil {
		return err
	}
	if !strings.HasPrefix(name, orderLock) {
		return nil
	}
	select {
	case s.orders <- struct{}{}:
		s.mu.Lock()
		s.ordered[name] = true
		s.mu.Unlock()
		return nil
	case <-ctx.Done():
		return errors.Join(ctx.Err(), s.files.Unlock(context.WithoutCancel(ctx), lockName(name)))
	}
}

func (s *storage) TryLock(ctx context.Context, name string) (bool, error) {
	if strings.HasPrefix(name, orderLock) {
		return false, errors.New("orders wait for their lock")
	}
	return s.files.TryLock(ctx, name)
}

func (s *storage) Unlock(ctx context.Context, name string) error {
	s.mu.Lock()
	held := s.ordered[name]
	delete(s.ordered, name)
	s.mu.Unlock()
	if held {
		<-s.orders
	}
	return s.files.Unlock(ctx, lockName(name))
}

// ordering reports whether an order is in progress.
func (s *storage) ordering() bool { return len(s.orders) > 0 }

// Certificates are stored as certificates/<issuer>/<name>/<name>.{crt,key,json}.
const certificatesDir = "certificates"

// certificateDirs lists the directories holding a certificate, of any issuer.
func (s *storage) certificateDirs(ctx context.Context) ([]string, error) {
	issuers, err := s.list(ctx, certificatesDir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, issuer := range issuers {
		names, err := s.list(ctx, issuer)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, names...)
	}
	return dirs, nil
}

func (s *storage) list(ctx context.Context, dir string) ([]string, error) {
	keys, err := s.files.List(ctx, dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return keys, err
}

// names returns the names with stored certificates.
func (s *storage) names(ctx context.Context) ([]string, error) {
	dirs, err := s.certificateDirs(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing stored certificates: %w", err)
	}
	var names []string
	for _, dir := range dirs {
		name := path.Base(dir)
		if rest, ok := strings.CutPrefix(name, certmagic.StorageKeys.Safe("*")); ok {
			name = "*" + rest
		}
		names = append(names, name)
	}
	return names, nil
}

// purge deletes a name's certificate and key. It waits for an order in progress.
func (s *storage) purge(ctx context.Context, name string, guard func(context.Context) error) error {
	dirs, err := s.certificateDirs(ctx)
	if err != nil {
		return err
	}
	var found []string
	for _, dir := range dirs {
		if path.Base(dir) == certmagic.StorageKeys.Safe(name) {
			found = append(found, dir)
		}
	}
	if len(found) == 0 && !s.ordering() {
		return nil
	}
	lock := lockName(orderLock + name)
	if err := s.files.Lock(ctx, lock); err != nil {
		return err
	}
	defer func() { _ = s.files.Unlock(context.WithoutCancel(ctx), lock) }()
	// An order that just finished can have stored another one.
	if dirs, err = s.certificateDirs(ctx); err != nil {
		return err
	}
	for _, dir := range dirs {
		if path.Base(dir) != certmagic.StorageKeys.Safe(name) {
			continue
		}
		if guard != nil {
			if err := guard(ctx); err != nil {
				return err
			}
		}
		if err := s.Delete(ctx, dir); err != nil {
			return err
		}
	}
	return nil
}
