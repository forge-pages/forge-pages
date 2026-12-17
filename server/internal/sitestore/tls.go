package sitestore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const tlsLockPoll = 10 * time.Millisecond

// TLSDir holds ACME accounts, certificates and private keys. CertMagic owns its contents.
func (s *Store) TLSDir() string { return filepath.Join(s.root, "tls") }

// TLSLockPath is the file LockTLS locks. It sits next to TLSDir so a restore can replace the directory.
func (s *Store) TLSLockPath() string { return filepath.Join(s.root, "tls.lock") }

// LockTLS coordinates access to TLSDir between processes on the same host. Writers hold the lock
// shared for each change; a backup or restore holds it exclusively. The kernel releases the lock if
// the process dies. Never hold it across network or database work.
func (s *Store) LockTLS(ctx context.Context, exclusive bool) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.TLSLockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the TLS lock: %w", err)
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	// Poll rather than block in flock, so ctx can interrupt the wait.
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing the file releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("locking %s: %w", s.TLSLockPath(), err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("waiting for the TLS lock: %w", ctx.Err())
		case <-time.After(tlsLockPoll):
		}
	}
}
