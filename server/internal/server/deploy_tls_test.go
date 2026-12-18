package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// gateTLS makes previews wait until the test opens it.
type gateTLS struct {
	mu      sync.Mutex
	ready   bool
	waiting chan struct{}
	open    chan error // what a wait returns
}

func newGateTLS() *gateTLS {
	return &gateTLS{waiting: make(chan struct{}, 10), open: make(chan error, 10)}
}

func (g *gateTLS) Changed()                                   {}
func (g *gateTLS) CheckProject(context.Context, string) error { return nil }
func (g *gateTLS) ProjectReady(_ context.Context, _ string, preview bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !preview || g.ready
}

func (g *gateTLS) WaitProject(ctx context.Context, label string, _ bool, progress func(stage, message string)) error {
	progress(apitypes.DeployStageCertificate, "waiting for the certificate of "+label)
	g.waiting <- struct{}{}
	select {
	case err := <-g.open:
		g.mu.Lock()
		g.ready = err == nil
		g.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestCLIDeployWaitsForTLS(t *testing.T) {
	e := newEnv(t, "")
	e.enable(e.mustLogin("alice", ""), "fakeforge/acme")
	gate := newGateTLS()
	e.srv.Deploy.TLS = gate
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	vars := e.githubActions("acme/docs", pr(9), "pull_request")
	outputs := func() string { b, _ := os.ReadFile(vars["GITHUB_OUTPUT"]); return string(b) }

	// The wait fails after the stream started: no URL, no outputs, no comment.
	gate.open <- apierr.BadGateway("tls_unavailable", "the CA is down")
	out, errOut, err := e.runCLI(vars, "deploy", dir, "--server", e.url, "--json")
	if ae, ok := apierr.As(err); !ok || ae.Code != "tls_unavailable" {
		t.Fatalf("got %v", err)
	}
	if out != "" || outputs() != "" || len(e.ff.Comments("acme/docs", 9)) != 0 {
		t.Fatalf("published a failed deploy: %q %q", out, outputs())
	}
	if !strings.Contains(errOut, "waiting for the certificate of docs") {
		t.Fatalf("stderr %q", errOut)
	}

	<-gate.waiting
	go func() {
		<-gate.waiting
		if len(e.ff.Comments("acme/docs", 9)) != 0 || outputs() != "" {
			t.Error("the URL was published before the site")
		}
		gate.open <- nil
	}()
	out, errOut, err = e.runCLI(vars, "deploy", dir, "--server", e.url, "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	var res apitypes.DeployResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.URL != e.siteURL("pr-9."+docs) {
		t.Fatalf("stdout must be only the result: %q (%v)", out, err)
	}
	if !strings.Contains(errOut, "waiting for the certificate of docs") || !strings.Contains(outputs(), res.URL) || len(e.ff.Comments("acme/docs", 9)) != 1 {
		t.Fatalf("stderr %q, outputs %q", errOut, outputs())
	}
	if code, body := e.body("pr-9."+docs, "/"); code != http.StatusOK || body != "preview" {
		t.Fatalf("%d %q", code, body)
	}
}

// A client that doesn't ask for a stream gets one JSON response after the wait, with its status.
func TestDeployWaitWithoutStream(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
	e.enable(alice, "fakeforge/acme")
	gate := newGateTLS()
	e.srv.Deploy.TLS = gate
	token := e.mint("acme/docs", pr(1))
	gate.open <- apierr.BadGateway("tls_unavailable", "the CA is down")
	_, err := e.deploy(token, apitypes.DeployRequest{}, site{"index.html": "x"})
	e.wantErr(err, http.StatusBadGateway, "tls_unavailable")

	// The failed first deploy leaves a registered project without deployments.
	var p apitypes.Project
	e.must(e.call("GET", "/api/v1/projects/docs", alice, nil, &p))
	gate.open <- nil
	if res := e.mustDeploy(token, apitypes.DeployRequest{}, site{"index.html": "x"}); res.Project != "docs" {
		t.Fatalf("%+v", res)
	}
}

// A CI job that is cancelled while its deploy waits publishes nothing and frees the repository.
func TestClientDisconnectEndsTheWait(t *testing.T) {
	e := newEnv(t, "")
	e.enable(e.mustLogin("alice", ""), "fakeforge/acme")
	gate := newGateTLS()
	e.srv.Deploy.TLS = gate
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	req := e.deployRequest(e.mint("acme/docs", pr(1)), apitypes.DeployRequest{}, site{"index.html": "cancelled"}).WithContext(ctx)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		done <- err
	}()
	<-gate.waiting
	cancel()
	if err := <-done; err == nil {
		t.Fatal("want a cancelled request")
	}
	staging := filepath.Join(e.cfg.DataDir, "staging")
	for range 500 {
		if entries, err := os.ReadDir(staging); err == nil && len(entries) == 0 {
			if code, _ := e.body("pr-1."+docs, "/"); code != http.StatusNotFound {
				t.Fatalf("published a cancelled deploy: %d", code)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the deploy keeps waiting without its client")
}
