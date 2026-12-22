// Package api is the typed client of the forge-pages HTTP API (/api/v1), used by the CLI
// commands and the TUI. Request and response bodies are the libs/apitypes wire types. Fetching
// never prints anything.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/version"
)

// DefaultTimeout bounds each API call, except uploads (see Client.Deploy).
const DefaultTimeout = 60 * time.Second

// maxResponse is the largest response body read.
const maxResponse = 16 << 20

// Client talks to one forge-pages server, optionally with a bearer token (a login session, a
// CI identity token or a project token). Its methods are safe for concurrent use.
type Client struct {
	server    string
	token     string
	timeout   time.Duration
	transport http.RoundTripper
}

// Option configures a Client.
type Option func(*Client)

// WithToken authenticates every request with a bearer token.
func WithToken(token string) Option { return func(c *Client) { c.token = token } }

// WithTimeout bounds each call (not uploads); 0 means no timeout.
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// WithTransport replaces the HTTP transport (tests).
func WithTransport(rt http.RoundTripper) Option { return func(c *Client) { c.transport = rt } }

// New returns a client for server, a URL without a trailing slash.
func New(server string, opts ...Option) *Client {
	c := &Client{server: server, timeout: DefaultTimeout}
	for _, o := range opts {
		o(c)
	}
	return c
}

// base is the server's URL for the generated request builders. They resolve paths relative to it, so
// without the slash they would drop the last segment of a server behind a path prefix.
func (c *Client) base() string { return strings.TrimSuffix(c.server, "/") + "/" }

// Server is the server's URL.
func (c *Client) Server() string { return c.server }

// HasToken reports whether requests carry a bearer token.
func (c *Client) HasToken() bool { return c.token != "" }

// Anonymous returns a copy that sends no token.
func (c *Client) Anonymous() *Client { return c.WithToken("") }

// WithToken returns a copy that sends token instead.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.token = token
	return &cp
}

// WithTimeout returns a copy whose calls time out after d.
func (c *Client) WithTimeout(d time.Duration) *Client {
	cp := *c
	cp.timeout = d
	return &cp
}

func (c *Client) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: c.transport}
}

func (c *Client) send(hc *http.Client, req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := c.roundTrip(hc, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return c.decode(req, resp, out)
}

// roundTrip sends req with the client's credentials. The caller closes the response body.
func (c *Client) roundTrip(hc *http.Client, req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", "forge-pages/"+version.Get().Version)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach %s: %w", c.server, err)
	}
	return resp, nil
}

// decode reads a JSON response into out (when not nil), or returns the error it carries.
func (c *Client) decode(req *http.Request, resp *http.Response, out any) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var e apitypes.ErrorResponse
		if json.Unmarshal(raw, &e) == nil && e.Error.Code != "" {
			e.Error.Status = resp.StatusCode
			return &e.Error
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", req.Method, req.URL.Path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected response from %s: %w", c.server, err)
		}
	}
	return nil
}

func (c *Client) sendEmpty(ctx context.Context, req *http.Request, buildErr error) error {
	if buildErr != nil {
		return buildErr
	}
	return c.send(c.httpClient(c.timeout), req.WithContext(ctx), nil)
}

// Defaults the CLI and the TUI send for lifetimes (the server's own defaults may differ).
const (
	DefaultTokenExpiry  = "365d"
	DefaultInviteExpiry = "7d"
)

// execute keeps the CLI's transport, response limits and error mapping around generated requests.
func execute[T any](ctx context.Context, c *Client, req *http.Request, buildErr error) (T, error) {
	var out T
	if buildErr != nil {
		return out, buildErr
	}
	err := c.send(c.httpClient(c.timeout), req.WithContext(ctx), &out)
	return out, err
}
