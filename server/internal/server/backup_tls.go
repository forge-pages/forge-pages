package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/sitestore"
)

// CertMagic stores a certificate as certificates/<issuer>/<name>/<name>.{key,crt,json} and an ACME
// account as acme/<issuer>/users/<email>/<user>.{json,key}. Each file is replaced atomically, but
// the files of one entry are written one after another.

// How long a backup waits for an entry that is being written before leaving it out, and how often
// it looks again. Writing one takes milliseconds; an entry that stays broken was cut off by a crash.
const (
	tlsSettleTimeout = 2 * time.Second
	tlsSettlePoll    = 25 * time.Millisecond
)

// tlsFiles maps slash-separated paths below a TLS directory to their contents.
type tlsFiles map[string][]byte

// snapshotTLS reads the live TLS state, coordinated with certificate rotation in a running server.
func snapshotTLS(ctx context.Context, live *sitestore.Store) (tlsFiles, error) {
	deadline := time.Now().Add(tlsSettleTimeout)
	for {
		unlock, err := live.LockTLS(ctx, true)
		if err != nil {
			return nil, err
		}
		files, err := readTLS(live.TLSDir())
		unlock()
		if err != nil {
			return nil, err
		}
		_, broken := files.check()
		if len(broken) == 0 {
			return files, nil
		}
		if time.Now().After(deadline) {
			// The server can't use these either and requests a replacement.
			for dir, err := range broken {
				slog.WarnContext(ctx, "backup: leaving out unusable TLS files", "dir", path.Join("tls", dir), "reason", err)
				maps.DeleteFunc(files, func(name string, _ []byte) bool { return path.Dir(name) == dir })
			}
			return files, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(tlsSettlePoll):
		}
	}
}

// readTLS reads the durable files below dir. A missing dir holds none. Links and special files are
// errors, since following them could read or restore something outside dir.
func readTLS(dir string) (tlsFiles, error) {
	files := tlsFiles{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			if name != "." && transientTLSDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		case name == ".":
			return errors.New("tls is not a directory")
		case !d.Type().IsRegular():
			return fmt.Errorf("tls/%s is not a regular file", name)
		case transientTLSFile(d.Name()):
			return nil
		}
		files[name], err = os.ReadFile(p) //nolint:gosec // G122: the caller holds the TLS lock or owns the snapshot
		return err
	})
	return files, err
}

// transientTLSDir reports whether a directory holds CertMagic's locks or pending challenges.
func transientTLSDir(name string) bool { return name == "locks" || name == "challenge_tokens" }

// transientTLSFile reports whether a file is a temporary file of an atomic write (all digits), a
// storage self-test or a key CertMagic withdrew as compromised.
func transientTLSFile(name string) bool {
	return strings.Trim(name, "0123456789") == "" || strings.HasPrefix(name, "rw_test_") || strings.HasSuffix(name, ".compromised")
}

// check counts the certificates and returns the directories of incomplete or mismatched entries.
// Expired certificates are fine.
func (files tlsFiles) check() (certificates int, broken map[string]error) {
	broken = map[string]error{}
	dirs := map[string]bool{}
	for name := range files {
		dirs[path.Dir(name)] = true
	}
	for dir := range dirs {
		switch {
		case path.Base(path.Dir(path.Dir(dir))) == "certificates":
			if err := files.checkCertificate(dir); err != nil {
				broken[dir] = err
			} else {
				certificates++
			}
		case path.Base(path.Dir(dir)) == "users":
			if err := files.checkAccount(dir); err != nil {
				broken[dir] = err
			}
		}
	}
	return certificates, broken
}

// only returns the content of the one file in dir with the given extension.
func (files tlsFiles) only(dir, ext string) ([]byte, error) {
	var found []string
	for name := range files {
		if path.Dir(name) == dir && path.Ext(name) == ext {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return nil, fmt.Errorf("has %d %s files instead of one", len(found), ext)
	}
	return files[found[0]], nil
}

func (files tlsFiles) checkCertificate(dir string) error {
	key, keyErr := files.only(dir, ".key")
	crt, crtErr := files.only(dir, ".crt")
	meta, metaErr := files.only(dir, ".json")
	if err := errors.Join(keyErr, crtErr, metaErr); err != nil {
		return err
	}
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	var resource struct {
		IssuerData struct {
			RenewalInfo struct {
				ID string `json:"_uniqueIdentifier"`
			} `json:"renewal_info"`
		} `json:"issuer_data"`
	}
	if err := json.Unmarshal(meta, &resource); err != nil {
		return fmt.Errorf("reading the certificate metadata: %w", err)
	}
	// Renewal information of the previous certificate would trigger another renewal after a restore.
	if id := resource.IssuerData.RenewalInfo.ID; id != "" && id != renewalID(leaf) {
		return errors.New("the metadata belongs to another certificate")
	}
	return nil
}

// renewalID is a certificate's ACME renewal information identifier (RFC 9773 §4.1).
func renewalID(leaf *x509.Certificate) string {
	serial, err := asn1.Marshal(leaf.SerialNumber)
	if err != nil || len(serial) < 3 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(leaf.AuthorityKeyId) + "." + base64.RawURLEncoding.EncodeToString(serial[2:])
}

func (files tlsFiles) checkAccount(dir string) error {
	registration, registrationErr := files.only(dir, ".json")
	key, keyErr := files.only(dir, ".key")
	if err := errors.Join(registrationErr, keyErr); err != nil {
		return err
	}
	if !json.Valid(registration) {
		return errors.New("the account registration is not valid JSON")
	}
	if block, _ := pem.Decode(key); block == nil || !strings.HasSuffix(block.Type, "PRIVATE KEY") {
		return errors.New("the account key is not a PEM private key")
	}
	return nil
}

// write creates dir with the files in it, readable by the current user only. It creates nothing if
// there are no files.
func (files tlsFiles) write(dir string) error {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, files[name], 0o600); err != nil {
			return err
		}
	}
	return nil
}
