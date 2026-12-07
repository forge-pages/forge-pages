// Package config loads the server config (server.yml).
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/libs/fpenv"
)

// DefaultPath is where the server looks for its config when --config is not given.
const (
	DefaultPath       = "/etc/forge-pages/server.yml"
	LegacyDefaultPath = "/etc/git-pages/server.yml"
)

// Forge types.
const (
	ForgeGitHub  = "github"
	ForgeGitLab  = "gitlab"
	ForgeForgejo = "forgejo"
	ForgeGitea   = "gitea"
	ForgeFake    = "fake"
)

// Server is the operator's server config (spec 5.1).
type Server struct {
	PublicURL         string `yaml:"public_url"`
	BaseDomain        string `yaml:"base_domain"`
	Listen            string `yaml:"listen"`
	InternalListen    string `yaml:"internal_listen"`
	DataDir           string `yaml:"data_dir"`
	EncryptionKey     string `yaml:"encryption_key"`
	EncryptionKeyFile string `yaml:"encryption_key_file"`

	OIDC struct {
		Audience    string   `yaml:"audience"`
		MaxTokenAge Duration `yaml:"max_token_age"`
	} `yaml:"oidc"`

	Forges []Forge `yaml:"forges"`

	Limits Limits `yaml:"limits"`

	Production struct {
		KeepDeployments int `yaml:"keep_deployments"`
	} `yaml:"production"`

	Previews struct {
		TTL Duration `yaml:"ttl"`
	} `yaml:"previews"`

	Sessions struct {
		TTL Duration `yaml:"ttl"`
	} `yaml:"sessions"`

	Domains struct {
		RecheckInterval Duration `yaml:"recheck_interval"`
		DetachAfter     Duration `yaml:"detach_after"`
		// ServerAddresses are the IPs custom-domain A/AAAA records must point at.
		// Default: the addresses base_domain resolves to.
		ServerAddresses []string `yaml:"server_addresses"`
	} `yaml:"domains"`

	GC struct {
		Interval Duration `yaml:"interval"`
	} `yaml:"gc"`

	Log struct {
		Format string `yaml:"format"` // text | json
		Level  string `yaml:"level"`  // debug | info | warn | error
	} `yaml:"log"`

	// Devseed is only honoured by binaries built with -tags devseed.
	Devseed yaml.Node `yaml:"devseed"`

	// Derived values, filled by Validate.
	encryptionKey []byte
	publicURL     *url.URL
}

// Limits for uploads and extraction (spec 3.7).
type Limits struct {
	MaxUploadSize    ByteSize `yaml:"max_upload_size"`
	MaxExtractedSize ByteSize `yaml:"max_extracted_size"`
	MaxFiles         int      `yaml:"max_files"`
	MaxFileSize      ByteSize `yaml:"max_file_size"`
	MaxPathLength    int      `yaml:"max_path_length"`
}

// Forge is one configured forge instance.
type Forge struct {
	Host       string `yaml:"host"`
	Type       string `yaml:"type"`
	URL        string `yaml:"url"`     // default https://<host>
	APIURL     string `yaml:"api_url"` // default per type
	OIDCIssuer string `yaml:"oidc_issuer"`
	OIDC       *bool  `yaml:"oidc"` // false: no CI identity tokens (deploy tokens only)
	OAuth      OAuth  `yaml:"oauth"`
}

// OAuth app credentials for human login.
type OAuth struct {
	ClientID         string   `yaml:"client_id"`
	ClientSecret     string   `yaml:"client_secret"`
	ClientSecretFile string   `yaml:"client_secret_file"`
	Scopes           []string `yaml:"scopes"`
	DeviceFlow       *bool    `yaml:"device_flow"`
}

// OIDCEnabled reports whether CI identity tokens from this forge are accepted.
func (f Forge) OIDCEnabled() bool { return f.OIDC == nil || *f.OIDC }

// DeviceFlowEnabled reports whether the OAuth device authorization grant should be used.
func (f Forge) DeviceFlowEnabled() bool {
	if f.OAuth.DeviceFlow != nil {
		return *f.OAuth.DeviceFlow
	}
	switch f.Type {
	case ForgeGitHub, ForgeGitLab, ForgeFake:
		return true
	}
	return false
}

// LoginEnabled reports whether OAuth login is configured for the forge.
func (f Forge) LoginEnabled() bool { return f.OAuth.ClientID != "" }

// Defaults returns a config with every default applied.
func Defaults() *Server {
	c := &Server{
		Listen:         ":8080",
		InternalListen: "127.0.0.1:8081",
		DataDir:        "/data",
		Limits: Limits{
			MaxUploadSize:    500 << 20,
			MaxExtractedSize: 2 << 30,
			MaxFiles:         50000,
			MaxFileSize:      100 << 20,
			MaxPathLength:    1024,
		},
	}
	c.OIDC.MaxTokenAge = Duration(10 * time.Minute)
	c.Production.KeepDeployments = 3
	c.Previews.TTL = Duration(14 * 24 * time.Hour)
	c.Sessions.TTL = Duration(2160 * time.Hour)
	c.Domains.RecheckInterval = Duration(6 * time.Hour)
	c.Domains.DetachAfter = Duration(7 * 24 * time.Hour)
	c.GC.Interval = Duration(10 * time.Minute)
	c.Log.Format = "text"
	c.Log.Level = "info"
	return c
}

// Load reads the config file at path (if non-empty), applies ${VAR} expansion,
// FORGE_PAGES_* environment overrides and *_file secrets, and validates the result.
func Load(path string) (*Server, error) {
	c := Defaults()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading server config: %w", err)
		}
		if err := c.parse(raw); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := applyEnv(reflect.ValueOf(c).Elem(), "FORGE_PAGES", fpenv.Lookup); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Parse parses YAML bytes on top of the defaults and validates (no env overrides). Used by tests.
func Parse(raw []byte) (*Server, error) {
	c := Defaults()
	if err := c.parse(raw); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Server) parse(raw []byte) error {
	expanded, err := expandEnv(raw, fpenv.Lookup)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(expanded))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return friendlyYAMLError(err)
	}
	return nil
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// expandEnv replaces ${VAR} and ${VAR:-default} outside of YAML comments. Unset variables without a
// default are an error.
func expandEnv(raw []byte, lookup func(string) (string, bool)) ([]byte, error) {
	var missing []string
	expand := func(m []byte) []byte {
		sub := envRef.FindSubmatch(m)
		name := string(sub[1])
		if v, ok := lookup(name); ok {
			return []byte(v)
		}
		if bytes.Contains(m, []byte(":-")) {
			return sub[2]
		}
		missing = append(missing, name)
		return m
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	for i, line := range lines {
		code, comment := splitComment(line)
		lines[i] = append(envRef.ReplaceAllFunc(code, expand), comment...)
	}
	out := bytes.Join(lines, nil)
	if len(missing) > 0 {
		return nil, fmt.Errorf("environment variable(s) referenced in config are not set: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// splitComment splits a YAML line before its comment: a # at the start of the line or after
// whitespace, outside of quotes.
func splitComment(line []byte) (code, comment []byte) {
	var quote byte
	for i, c := range line {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return line[:i:i], line[i:]
		}
	}
	return line, nil
}

func friendlyYAMLError(err error) error {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "yaml: unmarshal errors:\n")
	msg = strings.ReplaceAll(msg, "not found in type config.Server", "is not a known setting")
	msg = strings.ReplaceAll(msg, "not found in type config.", "is not a known setting in ")
	return errors.New(strings.TrimSpace(msg))
}

// applyEnv walks scalar fields and overrides them from PREFIX_<YAML_PATH> (or PREFIX_<YAML_PATH>_FILE).
func applyEnv(v reflect.Value, prefix string, lookup func(string) (string, bool)) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" || tag == "devseed" {
			continue
		}
		name := prefix + "_" + strings.ToUpper(tag)
		fv := v.Field(i)
		if fv.Kind() == reflect.Struct {
			if err := applyEnv(fv, name, lookup); err != nil {
				return err
			}
			continue
		}
		val, ok := lookup(name)
		if !ok {
			if file, fok := lookup(name + "_FILE"); fok && !strings.HasSuffix(name, "_FILE") {
				b, err := os.ReadFile(file)
				if err != nil {
					return fmt.Errorf("%s_FILE: %w", name, err)
				}
				val, ok = strings.TrimSpace(string(b)), true
			}
		}
		if !ok {
			continue
		}
		if err := setScalar(fv, val); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func setScalar(fv reflect.Value, val string) error {
	if s, ok := fv.Addr().Interface().(interface{ set(string) error }); ok {
		return s.set(val)
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(val)
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return fmt.Errorf("not a number: %q", val)
		}
		fv.SetInt(n)
	case reflect.Bool:
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("not a boolean: %q", val)
		}
		fv.SetBool(b)
	case reflect.Slice:
		if fv.Type().Elem().Kind() == reflect.String {
			parts := strings.Split(val, ",")
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			fv.Set(reflect.ValueOf(parts))
		}
	}
	return nil
}

// Validate checks the config, fills derived defaults and reads *_file secrets.
func (c *Server) Validate() error {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	if c.PublicURL == "" {
		add("public_url is required (e.g. https://pages.example.com)")
	} else if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		add("public_url must be an absolute http(s) URL, got %q", c.PublicURL)
	} else {
		u.Path = strings.TrimSuffix(u.Path, "/")
		c.PublicURL = u.String()
		c.publicURL = u
	}
	c.BaseDomain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(c.BaseDomain), "."))
	if c.BaseDomain == "" {
		add("base_domain is required (e.g. pages.example.com)")
	} else if strings.Contains(c.BaseDomain, ":") || strings.Contains(c.BaseDomain, "/") {
		add("base_domain must be a bare host name without port or scheme, got %q", c.BaseDomain)
	}
	if c.DataDir == "" {
		add("data_dir is required")
	}
	if c.OIDC.Audience == "" {
		c.OIDC.Audience = c.PublicURL
	}
	if c.Production.KeepDeployments < 1 {
		add("production.keep_deployments must be at least 1")
	}
	if c.Limits.MaxFiles < 1 || c.Limits.MaxUploadSize < 1 || c.Limits.MaxExtractedSize < 1 {
		add("limits must be positive")
	}
	switch c.Log.Format {
	case "text", "json":
	default:
		add("log.format must be text or json")
	}

	if c.EncryptionKey == "" && c.EncryptionKeyFile != "" {
		b, err := os.ReadFile(c.EncryptionKeyFile)
		if err != nil {
			add("encryption_key_file: %v", err)
		} else {
			c.EncryptionKey = strings.TrimSpace(string(b))
		}
	}
	if c.EncryptionKey != "" {
		key, err := base64.StdEncoding.DecodeString(c.EncryptionKey)
		if err != nil || len(key) != 32 {
			add("encryption key must be 32 bytes, base64-encoded (generate one with: openssl rand -base64 32)")
		}
		c.encryptionKey = key
	}

	seen := map[string]bool{}
	for i := range c.Forges {
		f := &c.Forges[i]
		f.Host = strings.ToLower(strings.TrimSpace(f.Host))
		if f.Host == "" {
			add("forges[%d].host is required", i)
			continue
		}
		if seen[f.Host] {
			add("forge %q is configured twice", f.Host)
		}
		seen[f.Host] = true
		switch f.Type {
		case ForgeGitHub, ForgeGitLab, ForgeForgejo, ForgeGitea, ForgeFake:
		default:
			add("forge %q: type %q is not supported; use one of github, gitlab, forgejo, gitea, fake", f.Host, f.Type)
		}
		if f.URL == "" {
			f.URL = "https://" + f.Host
		}
		f.URL = strings.TrimSuffix(f.URL, "/")
		if f.APIURL == "" {
			f.APIURL = defaultAPIURL(*f)
		}
		f.APIURL = strings.TrimSuffix(f.APIURL, "/")
		if f.OIDCIssuer == "" {
			f.OIDCIssuer = defaultIssuer(*f)
		}
		if f.OAuth.ClientSecret == "" && f.OAuth.ClientSecretFile != "" {
			b, err := os.ReadFile(f.OAuth.ClientSecretFile)
			if err != nil {
				add("forge %q: oauth.client_secret_file: %v", f.Host, err)
			} else {
				f.OAuth.ClientSecret = strings.TrimSpace(string(b))
			}
		}
		if f.OAuth.ClientID != "" && c.encryptionKey == nil && c.EncryptionKey == "" {
			add("forge %q has OAuth login configured, so encryption_key or encryption_key_file is required", f.Host)
		}
	}
	for _, a := range c.Domains.ServerAddresses {
		if net.ParseIP(a) == nil {
			add("domains.server_addresses: %q is not an IP address", a)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid server config:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}

func defaultAPIURL(f Forge) string {
	switch f.Type {
	case ForgeGitHub:
		if f.Host == "github.com" {
			return "https://api.github.com"
		}
		return f.URL + "/api/v3"
	case ForgeFake:
		return f.URL + "/api/v3"
	case ForgeGitLab:
		return f.URL + "/api/v4"
	default:
		return f.URL + "/api/v1"
	}
}

func defaultIssuer(f Forge) string {
	switch f.Type {
	case ForgeGitHub:
		if f.Host == "github.com" {
			return "https://token.actions.githubusercontent.com"
		}
		return f.URL + "/_services/token"
	case ForgeGitLab, ForgeFake:
		return f.URL
	default:
		return f.URL + "/api/actions"
	}
}

// EncryptionKeyBytes returns the decoded 32-byte key, or nil if none is configured.
func (c *Server) EncryptionKeyBytes() []byte { return c.encryptionKey }

// PublicHost returns the host[:port] of public_url.
func (c *Server) PublicHost() string {
	if c.publicURL == nil {
		return ""
	}
	return strings.ToLower(c.publicURL.Host)
}

// PublicScheme returns the scheme of public_url (http or https). Sites use the same scheme.
func (c *Server) PublicScheme() string {
	if c.publicURL == nil {
		return "https"
	}
	return c.publicURL.Scheme
}

// SiteURL returns the URL for a host under the base domain, carrying over public_url's port.
func (c *Server) SiteURL(host string) string {
	port := ""
	if c.publicURL != nil {
		port = c.publicURL.Port()
	}
	if port != "" && !strings.Contains(host, ":") && host != "" && strings.HasSuffix(host, c.BaseDomain) {
		host += ":" + port
	}
	return c.PublicScheme() + "://" + host
}

// Forge returns the forge config for a host.
func (c *Server) Forge(host string) (Forge, bool) {
	host = strings.ToLower(host)
	for _, f := range c.Forges {
		if f.Host == host {
			return f, true
		}
	}
	return Forge{}, false
}
