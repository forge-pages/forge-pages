package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func TestDeployResponses(t *testing.T) {
	const (
		dns    = `{"progress": {"stage": "dns", "message": "creating records"}}` + "\n"
		cert   = `{"progress": {"stage": "certificate", "message": "waiting"}}` + "\n"
		result = `{"result": {"url": "https://docs.example.com", "project": "docs"}}` + "\n"
	)
	for _, tt := range []struct {
		name, contentType, body string
		status                  int
		url, code               string
		stages                  []string
	}{
		{name: "no wait", contentType: "application/json", status: 201, body: `{"url": "https://docs.example.com"}`, url: "https://docs.example.com"},
		{name: "rejected", contentType: "application/json", status: 403, body: `{"error": {"code": "not_production_branch", "message": "no"}}`, code: "not_production_branch"},
		{name: "stream", contentType: apitypes.DeployStreamType, status: 200, body: dns + cert + cert + result, url: "https://docs.example.com", stages: []string{"dns", "certificate", "certificate"}},
		{name: "no newline at the end", contentType: apitypes.DeployStreamType + "; charset=utf-8", status: 200, body: dns + strings.TrimSpace(result), url: "https://docs.example.com", stages: []string{"dns"}},
		{name: "late error", contentType: apitypes.DeployStreamType, status: 200, body: dns + `{"error": {"code": "tls_timeout", "message": "too slow", "hint": "retry"}}` + "\n", code: "tls_timeout", stages: []string{"dns"}},
		{name: "unknown event", contentType: apitypes.DeployStreamType, status: 200, body: `{"later": 1}` + "\n" + result, url: "https://docs.example.com"},
		{name: "interrupted", contentType: apitypes.DeployStreamType, status: 200, body: dns, code: "deploy_interrupted", stages: []string{"dns"}},
		{name: "cut line", contentType: apitypes.DeployStreamType, status: 200, body: dns + result[:20], code: "deploy_interrupted", stages: []string{"dns"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var accept string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				accept = r.Header.Get("Accept")
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", tt.contentType)
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()
			var stages []string
			res, err := New(srv.URL).Deploy(context.Background(), apitypes.DeployRequest{},
				func(w io.Writer) error { _, err := io.WriteString(w, "archive"); return err },
				func(p apitypes.DeployProgress) { stages = append(stages, p.Stage) })
			if !strings.Contains(accept, apitypes.DeployStreamType) {
				t.Errorf("Accept %q", accept)
			}
			if !slices.Equal(stages, tt.stages) {
				t.Errorf("stages %q, want %q", stages, tt.stages)
			}
			if tt.code == "" {
				if err != nil || res.URL != tt.url {
					t.Fatalf("%+v, %v", res, err)
				}
				return
			}
			if e, ok := apierr.As(err); !ok || e.Code != tt.code || res.URL != "" {
				t.Fatalf("want %s, got %+v, %v", tt.code, res, err)
			}
		})
	}
}

func TestDeployCancelledDuringTheStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", apitypes.DeployStreamType)
		_, _ = fmt.Fprintln(w, `{"progress": {"stage": "dns"}}`)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	_, err := New(srv.URL).Deploy(ctx, apitypes.DeployRequest{}, func(io.Writer) error { return nil },
		func(apitypes.DeployProgress) { cancel() })
	if ctx.Err() == nil || err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatalf("got %v", err)
	}
}
