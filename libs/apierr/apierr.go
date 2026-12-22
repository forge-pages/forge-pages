// Package apierr is the error model shared by services and the HTTP API:
// {"error": {"code": "...", "message": "...", "hint": "..."}}.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Error is a client-facing error. Status is the HTTP status for errors from (or for) the API, and
// 0 for errors that never crossed HTTP (see New).
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	// RetryAfter is sent as the Retry-After header when set.
	RetryAfter time.Duration `json:"-"`
}

func (e *Error) Error() string {
	if e.Hint != "" {
		return e.Message + "\n" + e.Hint
	}
	return e.Message
}

// WithHint returns a copy with a hint.
func (e *Error) WithHint(format string, args ...any) *Error {
	c := *e
	c.Hint = fmt.Sprintf(format, args...)
	return &c
}

// WithRetryAfter returns a copy that tells the client how long to wait.
func (e *Error) WithRetryAfter(d time.Duration) *Error {
	c := *e
	c.RetryAfter = d
	return &c
}

func newf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// New is an error without an HTTP status, for clients reporting their own failures (a missing
// argument, no terminal) in the same {code, message, hint} shape as API errors.
func New(code, format string, args ...any) *Error {
	return newf(0, code, format, args...)
}

func BadRequest(code, format string, args ...any) *Error {
	return newf(http.StatusBadRequest, code, format, args...)
}

func Unauthorized(code, format string, args ...any) *Error {
	return newf(http.StatusUnauthorized, code, format, args...)
}

func Forbidden(code, format string, args ...any) *Error {
	return newf(http.StatusForbidden, code, format, args...)
}

func NotFound(code, format string, args ...any) *Error {
	return newf(http.StatusNotFound, code, format, args...)
}

func Conflict(code, format string, args ...any) *Error {
	return newf(http.StatusConflict, code, format, args...)
}

func TooLarge(code, format string, args ...any) *Error {
	return newf(http.StatusRequestEntityTooLarge, code, format, args...)
}

func TooManyRequests(code, format string, args ...any) *Error {
	return newf(http.StatusTooManyRequests, code, format, args...)
}

func BadGateway(code, format string, args ...any) *Error {
	return newf(http.StatusBadGateway, code, format, args...)
}

func Unavailable(code, format string, args ...any) *Error {
	return newf(http.StatusServiceUnavailable, code, format, args...)
}

func GatewayTimeout(code, format string, args ...any) *Error {
	return newf(http.StatusGatewayTimeout, code, format, args...)
}

// As extracts an *Error.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
