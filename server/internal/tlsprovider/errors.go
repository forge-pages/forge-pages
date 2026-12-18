package tlsprovider

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mholt/acmez/v3/acme"
)

var (
	// ErrReleased is returned when a name was released while work on it was in progress.
	ErrReleased = errors.New("the name was released")
	// ErrInUse is returned by Purge for a name that is in use again.
	ErrInUse = errors.New("the name is in use")
)

// Error is a failure whose text can be logged, stored and shown to users: it holds no credentials,
// tokens or control characters, and its length is bounded.
type Error struct {
	msg     string
	retryAt time.Time
	err     error
}

func (e *Error) Error() string { return e.msg }
func (e *Error) Unwrap() error { return e.err }

// RetryAt returns when the certificate authority or the DNS provider accepts another attempt. ok is
// false if it named no time.
func RetryAt(err error) (at time.Time, ok bool) {
	var e *Error
	if errors.As(err, &e) && !e.retryAt.IsZero() {
		return e.retryAt, true
	}
	return time.Time{}, false
}

// ConflictError reports DNS records that don't fit a project's routing.
type ConflictError struct {
	Label   string
	Records []Record
}

func (e *ConflictError) Error() string {
	found := make([]string, len(e.Records))
	for i, r := range e.Records {
		found[i] = r.Type + " at " + r.Name
	}
	return clean(fmt.Sprintf("DNS records conflict with the project name %q: %s. Remove them from the DNS zone or use another project name.",
		e.Label, strings.Join(found, ", ")))
}

// safe makes err presentable. It keeps the chain for errors.Is and errors.As.
func safe(err error, now time.Time) error {
	if err == nil {
		return nil
	}
	var (
		done     *Error
		conflict *ConflictError
		problem  acme.Problem
	)
	switch {
	case errors.As(err, &problem):
		return &Error{msg: clean("certificate authority: " + problemText(problem)), retryAt: caRetryAt(problem, now), err: err}
	case errors.As(err, &done):
		return done // CertMagic's wrapping repeats the name and adds nothing
	case errors.As(err, &conflict):
		return conflict
	}
	return &Error{msg: clean(err.Error()), err: err}
}

func problemText(p acme.Problem) string {
	text := p.Detail
	if text == "" {
		text = p.Title
	}
	for _, s := range p.Subproblems {
		text += "; " + s.Identifier.Value + ": " + s.Detail
	}
	if kind := strings.TrimPrefix(p.Type, acme.ProblemTypeNamespace); kind != "" {
		text += " (" + kind + ")"
	}
	return text
}

// rateLimitPause applies when the CA reports a rate limit without saying when it ends.
const rateLimitPause = time.Hour

// Let's Encrypt ends every rate limit message with the time it accepts the next attempt. The client
// library drops the Retry-After header, so the message is the only source.
var retryAfterRe = regexp.MustCompile(`(?i)retry after (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) UTC`)

func caRetryAt(p acme.Problem, now time.Time) time.Time {
	if p.Status != http.StatusTooManyRequests && p.Type != acme.ProblemTypeRateLimited {
		return time.Time{}
	}
	if m := retryAfterRe.FindStringSubmatch(problemText(p)); m != nil {
		if at, err := time.Parse(time.DateTime, m[1]); err == nil {
			return at
		}
	}
	return now.Add(rateLimitPause)
}

// maxErrorLen bounds error texts, which can quote whole response bodies.
const maxErrorLen = 500

// tokenRe matches strings that can be ACME tokens, thumbprints or challenge digests: 43 characters
// of base64url. Those practically always contain an uppercase letter, and host names never do.
var tokenRe = regexp.MustCompile(`[A-Za-z0-9_-]{43,}`)

func clean(s string) string {
	s = tokenRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.ToLower(m) == m {
			return m
		}
		return "[redacted]"
	})
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(s); len(r) > maxErrorLen {
		s = string(r[:maxErrorLen]) + "…"
	}
	return s
}
