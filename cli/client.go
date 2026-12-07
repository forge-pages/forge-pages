package cli

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/forge-pages/forge-pages/cli/internal/api"
	"github.com/forge-pages/forge-pages/cli/internal/credentials"
	"github.com/forge-pages/forge-pages/libs/apierr"
)

// session is the stored credentials, loaded once per command run.
type session struct {
	path string
	file *credentials.File
	err  error // loading failed; file is empty then
}

// credentials loads the credentials file on first use.
func (g *Globals) credentials() *session {
	if g.creds == nil {
		s := &session{}
		s.path, s.err = credentials.Path(g.env)
		if s.err == nil {
			s.file, s.err = credentials.Load(s.path)
		} else {
			s.file = &credentials.File{Servers: map[string]*credentials.Login{}}
		}
		g.creds = s
	}
	return g.creds
}

// saveCredentials writes the (changed) credentials file.
func (g *Globals) saveCredentials() error {
	s := g.credentials()
	if s.path == "" {
		return s.err
	}
	return s.file.Save(s.path)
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
		s = g.credentials().file.Default
	}
	if s == "" {
		return "", apierr.New("no_server", "no server given").
			WithHint("Pass --server https://pages.example.com, set FORGE_PAGES_SERVER, or log in first.")
	}
	return normalizeServer(s)
}

// client is an API client for the server, with the stored session when there is one; needLogin
// requires one. CI commands authenticate differently and use anonClient.
func (g *Globals) client(needLogin bool) (*api.Client, error) {
	c, err := g.anonClient()
	if err != nil {
		return nil, err
	}
	tok := g.credentials().file.Token(c.Server())
	if needLogin && tok == "" {
		return nil, apierr.New("not_logged_in", "you are not logged in to %s", c.Server()).
			WithHint("Run: git pages login --server %s", c.Server())
	}
	return c.WithToken(tok), nil
}

// anonClient is an API client for the server without a session.
func (g *Globals) anonClient(opts ...api.Option) (*api.Client, error) {
	srv, err := g.serverURL()
	if err != nil {
		return nil, err
	}
	return api.New(srv, opts...), nil
}
