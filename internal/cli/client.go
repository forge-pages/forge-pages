package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/forge-pages/forge-pages/internal/apierr"
	"github.com/forge-pages/forge-pages/internal/version"
)

// Credentials are stored in ~/.config/forge-pages/credentials.json (mode 0600), keyed by server URL.
type Credentials struct {
	Default string                  `json:"default,omitempty"`
	Servers map[string]*ServerLogin `json:"servers"`
}

// ServerLogin is a session on one server.
type ServerLogin struct {
	Token   string `json:"token"`
	Account string `json:"account,omitempty"`
}

func credentialsPath(g *Globals) (string, error) {
	dir := g.env("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "forge-pages", "credentials.json"), nil
}

func loadCredentials(g *Globals) (*Credentials, error) {
	c := &Credentials{Servers: map[string]*ServerLogin{}}
	p, err := credentialsPath(g)
	if err != nil {
		return c, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		p = filepath.Join(filepath.Dir(filepath.Dir(p)), "git-pages", "credentials.json")
		raw, err = os.ReadFile(p)
	}
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, c); err != nil {
		return c, fmt.Errorf("%s: %w", p, err)
	}
	if c.Servers == nil {
		c.Servers = map[string]*ServerLogin{}
	}
	return c, nil
}

func saveCredentials(g *Globals, c *Credentials) error {
	p, err := credentialsPath(g)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(c, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func normalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		scheme := "https://"
		if isLoopback(s) {
			scheme = "http://" // local dev servers don't serve TLS
		}
		s = scheme + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q", s)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

// isLoopback reports whether a scheme-less server address names this machine.
func isLoopback(hostport string) bool {
	host, _, _ := strings.Cut(hostport, "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// serverURL resolves --server, FORGE_PAGES_SERVER, or the most recent login.
func (g *Globals) serverURL() (string, error) {
	s := g.Server
	if s == "" {
		s = g.env("FORGE_PAGES_SERVER")
	}
	if s == "" {
		if c, err := loadCredentials(g); err == nil {
			s = c.Default
		}
	}
	if s == "" {
		return "", apierr.BadRequest("no_server", "no server given").
			WithHint("Pass --server https://pages.example.com, set FORGE_PAGES_SERVER, or log in first.")
	}
	return normalizeServer(s)
}

// Client is a small API client.
type Client struct {
	Server string
	Token  string
	HTTP   *http.Client
}

func (g *Globals) client(needLogin bool) (*Client, error) {
	srv, err := g.serverURL()
	if err != nil {
		return nil, err
	}
	c := &Client{Server: srv, HTTP: &http.Client{Timeout: 60 * time.Second}}
	creds, _ := loadCredentials(g)
	if l := creds.Servers[srv]; l != nil {
		c.Token = l.Token
	}
	if needLogin && c.Token == "" {
		return nil, apierr.Unauthorized("not_logged_in", "you are not logged in to %s", srv).
			WithHint("Run: git pages login --server %s", srv)
	}
	return c, nil
}

func (c *Client) url(path string) string { return c.Server + path }

// Do sends a JSON request and decodes the JSON response into out.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.send(req, out)
}

func (c *Client) send(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "forge-pages/"+version.Get().Version)
	if c.Token != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach %s: %w", c.Server, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error *apierr.Error `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != nil {
			e.Error.Status = resp.StatusCode
			return e.Error
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", req.Method, req.URL.Path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected response from %s: %w", c.Server, err)
		}
	}
	return nil
}
