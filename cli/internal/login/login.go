// Package login runs the login flow against a forge-pages server: start a device or browser
// login, then poll until it's done. The CLI (`login`, `link`) and the TUI (linking an identity)
// share it and differ only in how they show the steps.
package login

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// minLifetime is how long a login is waited for at least, whatever the server says.
const minLifetime = 60 * time.Second

// ErrExpired means the login wasn't completed in time.
var ErrExpired = apierr.New("login_expired", "the login timed out")

// ErrConfirmationRequired means the browser login showed a confirmation code that has to be
// passed to Session.Confirm before waiting again.
var ErrConfirmationRequired = errors.New("the browser login needs its confirmation code")

// PollInterval turns the server's poll interval in seconds into the wait between polls.
type PollInterval func(seconds int) time.Duration

// DefaultPollInterval waits what the server asks, at least a second.
func DefaultPollInterval(seconds int) time.Duration {
	return time.Duration(max(seconds, 1)) * time.Second
}

// Session is a started login.
type Session struct {
	Start apitypes.LoginStart

	client   *api.Client // sends no session token: polls are anonymous
	interval PollInterval
	deadline time.Time
	code     string
}

// Options configure Begin.
type Options struct {
	// Link keeps the client's session: the server links the new identity to its account. Without
	// Link, a rejected (stale) session is dropped and the login starts afresh.
	Link bool
	// Interval overrides DefaultPollInterval (tests).
	Interval PollInterval
}

// Begin starts a login with c.
func Begin(ctx context.Context, c *api.Client, req apitypes.LoginStartRequest, o Options) (*Session, error) {
	start, err := c.StartLogin(ctx, req)
	if e, ok := apierr.As(err); ok && e.Status == http.StatusUnauthorized && c.HasToken() && !o.Link {
		start, err = c.Anonymous().StartLogin(ctx, req) // stale session: start a fresh login
	}
	if err != nil {
		return nil, err
	}
	interval := o.Interval
	if interval == nil {
		interval = DefaultPollInterval
	}
	return &Session{
		Start:    start,
		client:   c.Anonymous(),
		interval: interval,
		deadline: time.Now().Add(max(time.Duration(start.ExpiresIn)*time.Second, minLifetime)),
	}, nil
}

// IsDevice reports whether this is a device flow login: the user enters UserCode at
// VerificationURI. Otherwise the user logs in at BrowserURL.
func (s *Session) IsDevice() bool { return s.Start.Mode == apitypes.LoginModeDevice }

// URL is the page to open in the browser.
func (s *Session) URL() string {
	if s.IsDevice() {
		return cmp.Or(s.Start.VerificationURIComplete, s.Start.VerificationURI)
	}
	return s.Start.BrowserURL
}

// Confirm sets the code a browser login showed; the next polls send it.
func (s *Session) Confirm(code string) { s.code = code }

// Wait polls until the login is done. When the server asks for the browser's confirmation code,
// confirm is called for it; with a nil confirm, Wait returns ErrConfirmationRequired instead, and
// can be called again after Confirm.
func (s *Session) Wait(ctx context.Context, confirm func(context.Context) (string, error)) (apitypes.LoginPoll, error) {
	for time.Now().Before(s.deadline) {
		select {
		case <-ctx.Done():
			return apitypes.LoginPoll{}, ctx.Err()
		case <-time.After(s.interval(s.Start.Interval)):
		}
		res, err := s.client.PollLogin(ctx, apitypes.LoginPollRequest{RequestID: s.Start.RequestID, ConfirmationCode: s.code})
		if err != nil {
			return res, err
		}
		switch res.Status {
		case apitypes.LoginDone:
			if res.Account == nil {
				res.Account = &apitypes.Account{}
			}
			return res, nil
		case apitypes.LoginConfirmationRequired:
			if confirm == nil {
				return res, ErrConfirmationRequired
			}
			code, err := confirm(ctx)
			if err != nil {
				return res, err
			}
			s.Confirm(code)
		}
	}
	return apitypes.LoginPoll{}, ErrExpired
}
