package compress

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIncompleteBodyAborts(t *testing.T) {
	rec := httptest.NewRecorder()
	w := NewWriter(rec, acceptedEncoding([]string{"gzip"}), http.StatusOK)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "half of the f")
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // a panic value, compared like net/http does
			t.Fatalf("recovered %v, want ErrAbortHandler", r)
		}
	}()
	w.Finish(1000)
}
