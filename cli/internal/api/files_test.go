package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
)

func TestDeploymentFile(t *testing.T) {
	const large = maxResponse + 1<<20
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pages/api/v1/projects/docs/deployments/7/files/content" || r.Header.Get("Authorization") != "Bearer session" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("request %s %v", r.URL, r.Header)
		}
		chunk := []byte(strings.Repeat("x", 1<<20))
		switch r.URL.Query().Get("path") {
		case "a b/large.bin":
			w.Header().Set("Content-Length", strconv.Itoa(large))
			for range large / len(chunk) {
				_, _ = w.Write(chunk)
			}
		case "slow.bin":
			_, _ = w.Write(chunk[:10])
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
			_, _ = w.Write(chunk[:10])
		case "cut.bin":
			w.Header().Set("Content-Length", strconv.Itoa(large))
			_, _ = w.Write(chunk)
		case "endless.bin":
			_, _ = w.Write(chunk[:10])
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
		case "nothing":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"file_not_found","message":"no such file"}}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL+"/pages", WithToken("session"), WithTimeout(50*time.Millisecond))
	get := func(ctx context.Context, file string) (int64, error) {
		body, err := c.DeploymentFile(ctx, "docs", 7, file)
		if err != nil {
			return 0, err
		}
		defer body.Close()
		return io.Copy(io.Discard, body)
	}
	ctx := context.Background()

	if n, err := get(ctx, "a b/large.bin"); err != nil || n != large {
		t.Errorf("large file: %d bytes, %v", n, err)
	}
	if n, err := get(ctx, "slow.bin"); err != nil || n != 20 {
		t.Errorf("a download that takes longer than a normal call: %d bytes, %v", n, err)
	}
	if _, err := get(ctx, "cut.bin"); !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), "interrupted") {
		t.Errorf("truncated file: %v", err)
	}
	if _, err := get(ctx, "nope"); !hasCode(err, "file_not_found") {
		t.Errorf("missing file: %v", err)
	}
	if _, err := get(ctx, "nothing"); err == nil {
		t.Error("accepted a response without a file")
	}
	cancelled, cancel := context.WithCancel(ctx)
	go func() { <-started; cancel() }()
	if _, err := get(cancelled, "endless.bin"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled download: %v", err)
	}
}

func hasCode(err error, code string) bool {
	e, ok := apierr.As(err)
	return ok && e.Code == code
}

func TestFilesOfAnOlderServer(t *testing.T) {
	code := "not_found"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"`+code+`","message":"no such API endpoint"}}`)
	}))
	defer srv.Close()
	c := New(srv.URL)
	calls := map[string]func() error{
		"list": func() error {
			_, err := c.DeploymentFiles(context.Background(), "docs", 7, "", ListOptions{})
			return err
		},
		"file": func() error { _, err := c.DeploymentFile(context.Background(), "docs", 7, "a"); return err },
	}
	for name, call := range calls {
		code = "not_found"
		if err := call(); !hasCode(err, "server_too_old") {
			t.Errorf("%s: %v", name, err)
		}
		code = "deployment_not_found"
		if err := call(); !hasCode(err, "deployment_not_found") {
			t.Errorf("%s of a missing deployment: %v", name, err)
		}
	}
}
