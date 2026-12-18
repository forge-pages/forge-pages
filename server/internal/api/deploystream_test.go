package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

func events(t *testing.T, body string) []apitypes.DeployEvent {
	t.Helper()
	var out []apitypes.DeployEvent
	for line := range strings.Lines(body) {
		var e apitypes.DeployEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func TestDeployStream(t *testing.T) {
	rec := httptest.NewRecorder()
	s := &deployStream{ctx: context.Background(), w: rec, interval: 5 * time.Millisecond}
	s.progress(apitypes.DeployProgress{Stage: apitypes.DeployStageDNS, Message: "creating records"})
	time.Sleep(40 * time.Millisecond)
	s.progress(apitypes.DeployProgress{Stage: apitypes.DeployStageActivating, Message: "publishing"})
	if !s.finish(&apitypes.DeployResult{URL: "https://docs.example.com"}, nil) {
		t.Fatal("the stream started")
	}
	n := rec.Body.Len()
	s.progress(apitypes.DeployProgress{Stage: "late"})
	time.Sleep(20 * time.Millisecond)
	if rec.Body.Len() != n {
		t.Fatal("wrote after the last line")
	}
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != apitypes.DeployStreamType || !rec.Flushed {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	es := events(t, rec.Body.String())
	if len(es) < 4 || es[1].Progress == nil || es[1].Progress.Stage != apitypes.DeployStageDNS {
		t.Fatalf("the current step isn't repeated: %s", rec.Body)
	}
	if last := es[len(es)-1]; last.Result == nil || last.Result.URL != "https://docs.example.com" || last.Progress != nil || last.Error != nil {
		t.Fatalf("last line %+v", last)
	}
}

func TestDeployStreamError(t *testing.T) {
	rec := httptest.NewRecorder()
	s := &deployStream{ctx: context.Background(), w: rec, interval: time.Hour}
	fail := func() *apierr.Error { return apierr.Conflict("superseded", "newer").WithHint("none") }
	if s.finish(nil, fail) || rec.Body.Len() != 0 {
		t.Fatal("an error without progress must keep its normal response")
	}
	s = &deployStream{ctx: context.Background(), w: rec, interval: time.Hour}
	s.progress(apitypes.DeployProgress{Stage: apitypes.DeployStageCertificate})
	s.finish(nil, fail)
	es := events(t, rec.Body.String())
	if e := es[len(es)-1].Error; e == nil || e.Code != "superseded" || e.Hint != "none" {
		t.Fatalf("%s", rec.Body)
	}
}

func TestAcceptsDeployStream(t *testing.T) {
	for accept, want := range map[string]bool{
		"": false, "*/*": false, "application/json": false,
		"application/x-ndjson": true, "application/x-ndjson, application/json": true, "application/json, application/x-ndjson;q=0.5": true,
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Accept", accept)
		if acceptsDeployStream(r) != want {
			t.Errorf("%q: want %v", accept, want)
		}
	}
}

func TestArchiveReaderReadsTheWholeBody(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, _ := mw.CreateFormField("archive")
	_, _ = io.WriteString(w, "data")
	_ = mw.WriteField("extra", "ignored")
	_ = mw.Close()
	open := func(raw []byte) (*archiveReader, *bytes.Reader) {
		body := bytes.NewReader(raw)
		mr := multipart.NewReader(body, mw.Boundary())
		part, err := mr.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		return &archiveReader{part: part, parts: mr, body: body}, body
	}
	r, body := open(append(bytes.Clone(buf.Bytes()), "epilogue"...))
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "data" || body.Len() != 0 {
		t.Fatalf("%q %v, %d bytes left", got, err, body.Len())
	}
	// An upload that breaks off after the archive is incomplete.
	r, _ = open(buf.Bytes()[:buf.Len()-10])
	if _, err := io.ReadAll(r); err == nil {
		t.Fatal("accepted a truncated body")
	}
}
