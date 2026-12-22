// Package httpjson is the JSON plumbing the API and the viewer endpoints share: response bodies,
// request bodies and the error a client sees.
package httpjson

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Write sends v as indented JSON with status.
func Write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// WriteError sends what the client may learn about err, unless the client is gone.
func WriteError(log *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	e := ClientError(log, r, err)
	if e == nil {
		return
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", Seconds(e.RetryAfter))
	}
	Write(w, e.Status, apitypes.ErrorResponse{Error: *e})
}

// Seconds is a Retry-After value: d in whole seconds, rounded up, at least 1.
func Seconds(d time.Duration) string {
	return strconv.Itoa(max(1, int((d+time.Second-1)/time.Second)))
}

// ClientError is what the client learns about err, or nil if the client is gone. API errors are
// passed on; anything else is logged and becomes a generic 500.
func ClientError(log *slog.Logger, r *http.Request, err error) *apierr.Error {
	if e, ok := apierr.As(err); ok {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	return &apierr.Error{Status: http.StatusInternalServerError, Code: "internal", Message: "internal server error"}
}

// Decode reads a JSON request body of at most limit bytes into out and rejects unknown fields. An
// empty body leaves out unchanged.
func Decode(r *http.Request, out any, limit int64) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return apierr.TooLarge("request_too_large", "request body is larger than %d bytes", tooLarge.Limit)
		}
		return apierr.BadRequest("invalid_request", "invalid JSON body: %v", err)
	}
	return nil
}
