package server_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/server/internal/config"
	"github.com/forge-pages/forge-pages/server/internal/server"
	"github.com/forge-pages/forge-pages/server/internal/sitestore"
	"github.com/forge-pages/forge-pages/server/internal/store"
)

const (
	tlsProduction = "tls/production/certificates/acme-v02.api.letsencrypt.org-directory/"
	tlsStaging    = "tls/staging/certificates/acme-staging-v02.api.letsencrypt.org-directory/"
	tlsAccount    = "tls/production/acme/acme-v02.api.letsencrypt.org-directory/users/ops@example.com/ops"
)

// newCertificate returns a self-signed certificate and its key as PEM.
func newCertificate(t *testing.T, name string) (crt, key string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// writeCertificate writes an entry the way CertMagic lays it out below issuer in root.
func writeCertificate(t *testing.T, root, issuer, name string) {
	t.Helper()
	crt, key := newCertificate(t, name)
	base := filepath.Join(root, issuer, name, name)
	writeFile(t, base+".crt", crt)
	writeFile(t, base+".key", key)
	writeFile(t, base+".json", fmt.Sprintf(`{"sans":[%q],"issuer_data":{"url":"https://acme.example/1"}}`, name))
}

// newDataDir is a stopped server's data dir without TLS state.
func newDataDir(t *testing.T) *config.Server {
	t.Helper()
	cfg := &config.Server{DataDir: t.TempDir()}
	if err := sitestore.New(cfg.DataDir).Init(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// tlsTree lists the files below root/tls with their contents.
func tlsTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, "tls"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

func TestBackupAndRestoreTLS(t *testing.T) {
	ctx := context.Background()
	cfg := newDataDir(t)
	writeCertificate(t, cfg.DataDir, tlsProduction, "wildcard_.pages.example.com")
	writeCertificate(t, cfg.DataDir, tlsStaging, "wildcard_.pages.example.com")
	_, accountKey := newCertificate(t, "account")
	writeFile(t, filepath.Join(cfg.DataDir, tlsAccount+".json"), `{"status":"valid"}`)
	writeFile(t, filepath.Join(cfg.DataDir, tlsAccount+".key"), accountKey)
	want := tlsTree(t, cfg.DataDir)
	for _, transient := range []string{
		"tls/production/locks/issue_cert_x.lock",
		"tls/production/acme/acme-v02.api.letsencrypt.org-directory/challenge_tokens/docs.example.com.json",
		tlsProduction + "wildcard_.pages.example.com/1234567890",
		tlsProduction + "wildcard_.pages.example.com/wildcard_.pages.example.com.key.compromised",
		"tls/production/rw_test_42",
	} {
		writeFile(t, filepath.Join(cfg.DataDir, transient), "transient")
	}

	snap := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(ctx, cfg, snap); err != nil {
		t.Fatal(err)
	}
	if got := tlsTree(t, snap); !maps.Equal(got, want) {
		t.Fatalf("snapshot holds %v, want %v", keys(got), keys(want))
	}
	if _, err := os.Stat(filepath.Join(snap, "tls.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("snapshot has the lock file: %v", err)
	}
	assertPrivate(t, filepath.Join(snap, "tls"))
	info, err := server.CheckSnapshot(ctx, snap)
	if err != nil || info.Certificates != 2 {
		t.Fatalf("check: %+v, %v", info, err)
	}
	if err := server.Backup(ctx, cfg, snap); err == nil {
		t.Error("backup overwrote an existing snapshot")
	}

	// fp-infra makes an extracted snapshot readable for the container's user.
	err = filepath.WalkDir(snap, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chmod(p, map[bool]os.FileMode{true: 0o755, false: 0o644}[d.IsDir()])
	})
	if err != nil {
		t.Fatal(err)
	}
	other := newDataDir(t)
	writeCertificate(t, other.DataDir, tlsProduction, "previous.example.com")
	if _, err := server.Restore(ctx, other, snap); err != nil {
		t.Fatal(err)
	}
	if got := tlsTree(t, other.DataDir); !maps.Equal(got, want) {
		t.Fatalf("restored %v, want %v", keys(got), keys(want))
	}
	assertPrivate(t, filepath.Join(other.DataDir, "tls"))
	assertNoLeftovers(t, other.DataDir)
}

func TestRestoreSnapshotWithoutTLSRemovesStaleKeys(t *testing.T) {
	ctx := context.Background()
	snap := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(ctx, newDataDir(t), snap); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(snap, "tls")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot of a server without TLS state has tls/: %v", err)
	}
	cfg := newDataDir(t)
	writeCertificate(t, cfg.DataDir, tlsProduction, "previous.example.com")
	info, err := server.Restore(ctx, cfg, snap)
	if err != nil || info.Certificates != 0 {
		t.Fatalf("restore: %+v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "tls")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("keys of the previous installation survived: %v", err)
	}
	assertNoLeftovers(t, cfg.DataDir)
}

func TestCheckSnapshotRejectsBrokenTLS(t *testing.T) {
	ctx := context.Background()
	const name = "docs.example.com"
	entry := tlsProduction + name + "/" + name
	for test, breakIt := range map[string]func(t *testing.T, dir string){
		"missing key": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, entry+".key")); err != nil {
				t.Fatal(err)
			}
		},
		"missing metadata": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, entry+".json")); err != nil {
				t.Fatal(err)
			}
		},
		"key of another certificate": func(t *testing.T, dir string) {
			_, key := newCertificate(t, name)
			writeFile(t, filepath.Join(dir, entry+".key"), key)
		},
		"metadata of another certificate": func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, entry+".json"), `{"issuer_data":{"renewal_info":{"_uniqueIdentifier":"b3RoZXI.AQ"}}}`)
		},
		"account without a key": func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, tlsAccount+".json"), `{}`)
		},
		"linked file": func(t *testing.T, dir string) {
			if err := os.Symlink("/etc/passwd", filepath.Join(dir, "tls", "link")); err != nil {
				t.Fatal(err)
			}
		},
		"linked directory": func(t *testing.T, dir string) {
			if err := os.Rename(filepath.Join(dir, "tls"), filepath.Join(dir, "elsewhere")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere", filepath.Join(dir, "tls")); err != nil {
				t.Fatal(err)
			}
		},
		"not a directory": func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, "tls")); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "tls"), "file")
		},
	} {
		t.Run(test, func(t *testing.T) {
			source := newDataDir(t)
			writeCertificate(t, source.DataDir, tlsProduction, name)
			snap := filepath.Join(t.TempDir(), "snap")
			if err := server.Backup(ctx, source, snap); err != nil {
				t.Fatal(err)
			}
			breakIt(t, snap)
			if _, err := server.CheckSnapshot(ctx, snap); err == nil || !strings.Contains(err.Error(), "tls") {
				t.Fatalf("check: %v", err)
			} else if strings.Contains(err.Error(), "PRIVATE KEY-----") {
				t.Fatalf("error shows key material: %v", err)
			}
			cfg := newDataDir(t)
			writeCertificate(t, cfg.DataDir, tlsProduction, "current.example.com")
			before := tlsTree(t, cfg.DataDir)
			if _, err := server.Restore(ctx, cfg, snap); err == nil {
				t.Fatal("restore accepted a broken snapshot")
			}
			if got := tlsTree(t, cfg.DataDir); !maps.Equal(got, before) {
				t.Fatalf("failed restore changed the TLS state: %v", keys(got))
			}
		})
	}
}

func TestBackupLeavesOutEntriesCutOffByACrash(t *testing.T) {
	ctx := context.Background()
	cfg := newDataDir(t)
	writeCertificate(t, cfg.DataDir, tlsProduction, "good.example.com")
	want := tlsTree(t, cfg.DataDir)
	writeCertificate(t, cfg.DataDir, tlsProduction, "torn.example.com")
	_, key := newCertificate(t, "torn.example.com")
	writeFile(t, filepath.Join(cfg.DataDir, tlsProduction+"torn.example.com/torn.example.com.key"), key)
	snap := filepath.Join(t.TempDir(), "snap")
	if err := server.Backup(ctx, cfg, snap); err != nil {
		t.Fatal(err)
	}
	if got := tlsTree(t, snap); !maps.Equal(got, want) {
		t.Fatalf("snapshot holds %v, want %v", keys(got), keys(want))
	}
	if _, err := server.CheckSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
}

// The tests below run the writer in another process, as a backup runs next to the server.

const tlsWriterEnv = "FORGE_PAGES_TEST_TLS_WRITER"

// startTLSWriter runs TestTLSWriterProcess in another process and waits until it is ready.
func startTLSWriter(t *testing.T, mode, dataDir string) (stop func()) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestTLSWriterProcess$", "-test.timeout=60s") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(), tlsWriterEnv+"="+mode+":"+dataDir)
	cmd.Stderr = os.Stderr
	// The writer exits when its stdin closes, so it can't outlive this process.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = stdin.Close()
	}
	t.Cleanup(stop)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("TLS writer process: %q, %v", line, err)
	}
	return stop
}

func TestTLSWriterProcess(t *testing.T) {
	mode, dataDir, ok := strings.Cut(os.Getenv(tlsWriterEnv), ":")
	if !ok {
		t.Skip("helper process of the cross-process backup tests")
	}
	ctx := context.Background()
	if mode == "hold" {
		if _, err := sitestore.New(dataDir).LockTLS(ctx, false); err != nil {
			t.Fatal(err)
		}
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	closed := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(closed)
	}()
	for i := 0; ; i++ {
		rotateCertificate(t, dataDir)
		if i == 0 {
			fmt.Println("ready")
		}
		select {
		case <-closed:
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// rotateCertificate replaces one certificate in CertMagic's write order, one file at a time.
func rotateCertificate(t *testing.T, dataDir string) {
	const name = "rotating.example.com"
	crt, key := newCertificate(t, name)
	s := sitestore.New(dataDir)
	for _, f := range []struct{ ext, content string }{{".key", key}, {".crt", crt}, {".json", `{}`}} {
		unlock, err := s.LockTLS(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dataDir, tlsProduction+name, name+f.ext)
		writeFile(t, path+".new", f.content)
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
		unlock()
		time.Sleep(5 * time.Millisecond) // long enough for backups to find half-written entries
	}
}

func TestBackupDuringRotationInAnotherProcess(t *testing.T) {
	ctx := context.Background()
	cfg := newDataDir(t)
	startTLSWriter(t, "rotate", cfg.DataDir)
	seen := map[string]bool{}
	for i := range 20 {
		snap := filepath.Join(t.TempDir(), fmt.Sprint(i))
		if err := server.Backup(ctx, cfg, snap); err != nil {
			t.Fatal(err)
		}
		base := filepath.Join(snap, tlsProduction, "rotating.example.com", "rotating.example.com")
		if _, err := tls.LoadX509KeyPair(base+".crt", base+".key"); err != nil {
			t.Fatalf("backup %d: %v", i, err)
		}
		if info, err := server.CheckSnapshot(ctx, snap); err != nil || info.Certificates != 1 {
			t.Fatalf("backup %d: %+v, %v", i, info, err)
		}
		b, err := os.ReadFile(base + ".crt")
		if err != nil {
			t.Fatal(err)
		}
		seen[string(b)] = true
	}
	if len(seen) < 2 {
		t.Fatal("the certificate never rotated during the backups")
	}
}

func TestBackupWaitsForWriterInAnotherProcess(t *testing.T) {
	cfg := newDataDir(t)
	writeCertificate(t, cfg.DataDir, tlsProduction, "docs.example.com")
	kill := startTLSWriter(t, "hold", cfg.DataDir)

	short, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "blocked")
	if err := server.Backup(short, cfg, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("backup while another process writes: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed backup left files behind: %v, %v", entries, err)
	}

	// A crashed writer doesn't block backups.
	kill()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Backup(ctx, cfg, dir); err != nil {
		t.Fatal(err)
	}
}

// assertPrivate checks that only the owner can access anything below dir.
func assertPrivate(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v", p, info.Mode())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// assertNoLeftovers checks that a restore removed its temporary directory with the old keys in it.
func assertNoLeftovers(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("restore left %s behind", e.Name())
		}
	}
}

func keys(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }
