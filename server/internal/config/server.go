// Package config loads the server config (server.yml).
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/fpenv"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
)

// DefaultPath is where the server looks for its config when --config is not given.
const DefaultPath = "/etc/forge-pages/server.yml"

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
	Web struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"web"`
	PublicURL         string `yaml:"public_url"`
	BaseDomain        string `yaml:"base_domain"`
	Listen            string `yaml:"listen"`
	HTTPSListen       string `yaml:"https_listen"` // ignored in local HTTP mode
	InternalListen    string `yaml:"internal_listen"`
	DataDir           string `yaml:"data_dir"`
	EncryptionKey     string `yaml:"encryption_key"`
	EncryptionKeyFile string `yaml:"encryption_key_file"`

	// TLS is required outside local HTTP mode, and an error in it (see LocalHTTP).
	TLS TLS `yaml:"tls"`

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

	// Access holds the viewer protection defaults and limits (spec 11).
	Access Access `yaml:"access"`

	Domains struct {
		RecheckInterval Duration `yaml:"recheck_interval"`
		DetachAfter     Duration `yaml:"detach_after"`
		// MaxPerProject caps the custom domains one project can claim (ADR-0010).
		MaxPerProject int `yaml:"max_per_project"`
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
	encryptionKey  []byte
	publicURL      *url.URL
	tlsSection     bool // the file has a tls section, even an empty one
	trustedProxies []netip.Prefix
}

// Access configures environment protection (spec 5.1 "viewer settings", spec 11). Server defaults
// impose no restriction on project or PR overrides.
type Access struct {
	Production struct {
		Default string `yaml:"default"`
	} `yaml:"production"`
	Previews struct {
		Default string `yaml:"default"`
	} `yaml:"previews"`
	Sessions struct {
		Password Duration `yaml:"password"`
		OAuth    Duration `yaml:"oauth"`
	} `yaml:"sessions"`
	PasswordAttempts struct {
		PerIPAndPolicyPerMinute int `yaml:"per_ip_and_policy_per_minute"`
		PerIPPerMinute          int `yaml:"per_ip_per_minute"`
	} `yaml:"password_attempts"`
	// TrustedProxies are the reverse proxies (IP addresses or CIDR prefixes) whose X-Forwarded-For
	// header names the client the sign-in limits count. Empty: the TCP peer is the client.
	TrustedProxies []string `yaml:"trusted_proxies"`
}

// TLS configures the managed certificates (spec 10).
type TLS struct {
	HTTP3   bool    `yaml:"http3"`
	Email   string  `yaml:"email"`   // ACME account contact
	Staging bool    `yaml:"staging"` // use Let's Encrypt staging, with its own storage
	Porkbun Porkbun `yaml:"porkbun"`
}

func defaultTLS() TLS { return TLS{HTTP3: true} }

// Porkbun is the DNS zone that contains the base domain, and the API credentials for it.
type Porkbun struct {
	Zone             string `yaml:"zone"`
	APIKey           string `yaml:"api_key"`
	APIKeyFile       string `yaml:"api_key_file"`
	SecretAPIKey     string `yaml:"secret_api_key"`
	SecretAPIKeyFile string `yaml:"secret_api_key_file"`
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
	OIDC       *bool  `yaml:"oidc"` // false: no CI identity tokens (project tokens only)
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
	return forgeTypes[f.Type].deviceFlow
}

// forgeType is what differs between forge types.
type forgeType struct {
	deviceFlow bool   // supports the OAuth device flow by default
	apiPath    string // API base below the forge URL
	issuerPath string // CI identity token issuer below the forge URL
}

var forgeTypes = map[string]forgeType{
	ForgeGitHub:  {deviceFlow: true, apiPath: "/api/v3", issuerPath: "/_services/token"}, // GitHub Enterprise Server
	ForgeGitLab:  {deviceFlow: true, apiPath: "/api/v4"},
	ForgeForgejo: {apiPath: "/api/v1", issuerPath: "/api/actions"},
	ForgeGitea:   {apiPath: "/api/v1", issuerPath: "/api/actions"},
	// dev/fakeforge serves a GitHub-style API and is its own issuer.
	ForgeFake: {deviceFlow: true, apiPath: "/api/v3"},
}

// LoginEnabled reports whether OAuth login is configured for the forge.
func (f Forge) LoginEnabled() bool { return f.OAuth.ClientID != "" }

// Defaults returns a config with every default applied.
func Defaults() *Server {
	c := &Server{
		Listen:         ":8080",
		HTTPSListen:    ":8443",
		TLS:            defaultTLS(),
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
	c.Web.Enabled = true
	c.OIDC.MaxTokenAge = Duration(10 * time.Minute)
	c.Production.KeepDeployments = 3
	c.Previews.TTL = Duration(14 * 24 * time.Hour)
	c.Sessions.TTL = Duration(2160 * time.Hour)
	c.Access.Production.Default = apitypes.AccessPublic
	c.Access.Previews.Default = apitypes.AccessPublic
	c.Access.Sessions.Password = Duration(7 * 24 * time.Hour)
	c.Access.Sessions.OAuth = Duration(7 * 24 * time.Hour)
	c.Access.PasswordAttempts.PerIPAndPolicyPerMinute = 5
	c.Access.PasswordAttempts.PerIPPerMinute = 30
	c.Domains.RecheckInterval = Duration(6 * time.Hour)
	c.Domains.DetachAfter = Duration(7 * 24 * time.Hour)
	c.Domains.MaxPerProject = 5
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
	if err := c.finish(); err != nil {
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
	if err := c.finish(); err != nil {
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
	// The decoded struct can't tell an empty tls section from a missing one.
	var sections struct {
		TLS yaml.Node `yaml:"tls"`
	}
	if err := yaml.Unmarshal(expanded, &sections); err != nil {
		return friendlyYAMLError(err)
	}
	c.tlsSection = sections.TLS.Kind != 0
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

// yamlValue is the start of a setting's value, which yaml.v3 quotes when it has the wrong type.
var yamlValue = regexp.MustCompile("(?s)(cannot unmarshal \\S+) `.*` into")

// friendlyYAMLError lists decoding problems one per line. yaml.v3 reports unknown fields only as
// text ("field x not found in type config.Server"), so their wording is rewritten here. Values are
// left out, because a misplaced one can be a secret.
func friendlyYAMLError(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	msgs := make([]string, len(te.Errors))
	for i, m := range te.Errors {
		m = yamlValue.ReplaceAllString(m, "$1 into")
		m = strings.Replace(m, "not found in type config.Server", "is not a known setting", 1)
		msgs[i] = strings.Replace(m, "not found in type config.", "is not a known setting in ", 1)
	}
	return errors.New(strings.Join(msgs, "\n"))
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
		if tag == "" || tag == "-" || f.Type == reflect.TypeFor[yaml.Node]() {
			continue // raw YAML sections have no scalar settings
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

// finish normalizes the config, reads *_file secrets and validates the result.
func (c *Server) finish() error {
	c.normalize()
	errs := c.loadSecrets()
	errs = append(errs, c.validate()...)
	if len(errs) > 0 {
		return fmt.Errorf("invalid server config:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}

// normalize canonicalizes values and fills the defaults derived from other settings.
func (c *Server) normalize() {
	if u, err := url.Parse(c.PublicURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		u.Path = strings.TrimSuffix(u.Path, "/")
		c.PublicURL = u.String()
		c.publicURL = u
	}
	c.BaseDomain = normalizeName(c.BaseDomain)
	c.TLS.Email = strings.TrimSpace(c.TLS.Email)
	c.TLS.Porkbun.Zone = normalizeName(c.TLS.Porkbun.Zone)
	c.TLS.Porkbun.APIKey = strings.TrimSpace(c.TLS.Porkbun.APIKey)
	c.TLS.Porkbun.SecretAPIKey = strings.TrimSpace(c.TLS.Porkbun.SecretAPIKey)
	if c.OIDC.Audience == "" {
		c.OIDC.Audience = c.PublicURL
	}
	c.Log.Level = strings.ToLower(c.Log.Level)
	c.Access.Production.Default = strings.ToLower(strings.TrimSpace(c.Access.Production.Default))
	c.Access.Previews.Default = strings.ToLower(strings.TrimSpace(c.Access.Previews.Default))
	for i := range c.Forges {
		f := &c.Forges[i]
		f.Host = strings.ToLower(strings.TrimSpace(f.Host))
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
	}
}

func normalizeName(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

// validName reports whether s is a host name with at least min labels that can't be read as an IP
// address.
func validName(s string, min int) bool {
	labels := strings.Split(s, ".")
	if len(s) > 253 || len(labels) < min {
		return false
	}
	for _, l := range labels {
		if !repoconfig.ValidLabel(l) {
			return false
		}
	}
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// loadSecrets reads secrets from their *_file settings and decodes the encryption key.
func (c *Server) loadSecrets() []string {
	var errs []string
	if c.EncryptionKey == "" && c.EncryptionKeyFile != "" {
		b, err := os.ReadFile(c.EncryptionKeyFile)
		if err != nil {
			errs = append(errs, fmt.Sprintf("encryption_key_file: %v", err))
		} else {
			c.EncryptionKey = strings.TrimSpace(string(b))
		}
	}
	if c.EncryptionKey != "" {
		key, err := base64.StdEncoding.DecodeString(c.EncryptionKey)
		if err != nil || len(key) != 32 {
			errs = append(errs, "encryption key must be 32 bytes, base64-encoded (generate one with: openssl rand -base64 32)")
		}
		c.encryptionKey = key
	}
	for _, k := range []struct {
		name, file string
		value      *string
	}{
		{"api_key", c.TLS.Porkbun.APIKeyFile, &c.TLS.Porkbun.APIKey},
		{"secret_api_key", c.TLS.Porkbun.SecretAPIKeyFile, &c.TLS.Porkbun.SecretAPIKey},
	} {
		if *k.value != "" || k.file == "" {
			continue
		}
		b, err := os.ReadFile(k.file)
		if err != nil {
			errs = append(errs, fmt.Sprintf("tls.porkbun.%s_file: %v", k.name, err))
		}
		*k.value = strings.TrimSpace(string(b))
	}
	for i := range c.Forges {
		f := &c.Forges[i]
		if f.OAuth.ClientSecret == "" && f.OAuth.ClientSecretFile != "" {
			b, err := os.ReadFile(f.OAuth.ClientSecretFile)
			if err != nil {
				errs = append(errs, fmt.Sprintf("forge %q: oauth.client_secret_file: %v", f.Host, err))
			} else {
				f.OAuth.ClientSecret = strings.TrimSpace(string(b))
			}
		}
	}
	return errs
}

// validate checks the normalized config. It changes nothing.
func (c *Server) validate() []string {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	switch {
	case c.PublicURL == "":
		add("public_url is required (e.g. https://pages.example.com)")
	case c.publicURL == nil:
		add("public_url must be an absolute http(s) URL, got %q", c.PublicURL)
	}
	switch {
	case c.BaseDomain == "":
		add("base_domain is required (e.g. pages.example.com)")
	case !validName(c.BaseDomain, 1):
		add("base_domain must be a bare host name without port or scheme, got %q", c.BaseDomain)
	default:
		errs = append(errs, c.validateTLS()...)
	}
	if c.DataDir == "" {
		add("data_dir is required")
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
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(c.Log.Level)); err != nil {
		add("log.level must be debug, info, warn or error, got %q", c.Log.Level)
	}

	seen := map[string]bool{}
	for i, f := range c.Forges {
		if f.Host == "" {
			add("forges[%d].host is required", i)
			continue
		}
		if seen[f.Host] {
			add("forge %q is configured twice", f.Host)
		}
		seen[f.Host] = true
		if _, ok := forgeTypes[f.Type]; !ok {
			add("forge %q: type %q is not supported; use one of github, gitlab, forgejo, gitea, fake", f.Host, f.Type)
		}
		if f.OAuth.ClientID != "" && c.encryptionKey == nil && c.EncryptionKey == "" {
			add("forge %q has OAuth login configured, so encryption_key or encryption_key_file is required", f.Host)
		}
	}
	errs = append(errs, c.validateAccess()...)
	if c.Domains.MaxPerProject < 1 {
		add("domains.max_per_project must be at least 1")
	}
	for _, a := range c.Domains.ServerAddresses {
		if net.ParseIP(a) == nil {
			add("domains.server_addresses: %q is not an IP address", a)
		}
	}
	return errs
}

// validateAccess checks the protection defaults: only public and private can be server defaults.
func (c *Server) validateAccess() []string {
	var errs []string
	for _, d := range []struct{ name, value string }{
		{"access.production.default", c.Access.Production.Default},
		{"access.previews.default", c.Access.Previews.Default},
	} {
		switch d.value {
		case apitypes.AccessPublic, apitypes.AccessPrivate:
		case apitypes.AccessPassword:
			errs = append(errs, fmt.Sprintf("%s can't be password: a server default has no password; use public or private, and set passwords per project", d.name))
		default:
			errs = append(errs, fmt.Sprintf("%s must be public or private, got %q", d.name, d.value))
		}
	}
	if c.Access.Sessions.Password <= 0 || c.Access.Sessions.OAuth <= 0 {
		errs = append(errs, "access.sessions.password and access.sessions.oauth must be positive durations")
	}
	if c.Access.PasswordAttempts.PerIPAndPolicyPerMinute < 1 || c.Access.PasswordAttempts.PerIPPerMinute < 1 {
		errs = append(errs, "access.password_attempts limits must be positive")
	}
	c.trustedProxies = nil
	for _, v := range c.Access.TrustedProxies {
		p, err := netip.ParsePrefix(v)
		if err != nil {
			a, aerr := netip.ParseAddr(v)
			if aerr != nil {
				errs = append(errs, fmt.Sprintf("access.trusted_proxies: %q is neither an IP address nor a CIDR prefix", v))
				continue
			}
			p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
		}
		c.trustedProxies = append(c.trustedProxies, p.Masked())
	}
	return errs
}

// TrustedProxies are the parsed access.trusted_proxies, filled by Validate.
func (c *Server) TrustedProxies() []netip.Prefix { return c.trustedProxies }

// validateTLS checks the settings that depend on whether the base domain is local. Its messages never
// contain the Porkbun keys, or a value that may be one in the wrong place.
func (c *Server) validateTLS() []string {
	var errs []string
	add := func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }

	if c.LocalHTTP() {
		if c.tlsSection || c.TLS != defaultTLS() {
			add("tls is not supported with the local base_domain %q, which is served over plain HTTP; remove the tls section", c.BaseDomain)
		}
		return errs
	}
	if c.publicURL != nil {
		if c.publicURL.Scheme != "https" {
			add("public_url must use https unless base_domain is localhost or ends in .localhost")
		}
		if !validName(hosts.Normalize(c.publicURL.Host), 2) {
			add("public_url must have a fully qualified host name, which gets a certificate")
		}
	}
	seen := map[string]string{}
	for _, l := range []struct{ name, addr string }{
		{"listen", c.Listen}, {"https_listen", c.HTTPSListen}, {"internal_listen", c.InternalListen},
	} {
		_, port, err := net.SplitHostPort(l.addr)
		if err != nil || port == "" {
			add("%s must be an address like :8443 or 127.0.0.1:8081, got %q", l.name, l.addr)
			continue
		}
		if other := seen[l.addr]; other != "" && port != "0" {
			add("%s and %s must be different addresses, both are %q", other, l.name, l.addr)
		}
		seen[l.addr] = l.name
	}

	if !c.tlsSection && c.TLS == defaultTLS() {
		add("a tls section is required unless base_domain is localhost or ends in .localhost")
		return errs
	}
	if c.TLS.Email == "" {
		add("tls.email is required (the contact for the Let's Encrypt account)")
	} else if a, err := mail.ParseAddress(c.TLS.Email); err != nil || a.Address != c.TLS.Email {
		add("tls.email must be a plain email address")
	}
	switch zone := c.TLS.Porkbun.Zone; {
	case zone == "":
		add("tls.porkbun.zone is required (the domain at Porkbun that contains base_domain, e.g. example.com)")
	case !validName(zone, 2):
		add("tls.porkbun.zone must be a domain name like example.com")
	case !hosts.UnderBase(c.BaseDomain, zone):
		add("tls.porkbun.zone %q must be base_domain %q or one of its parent domains", zone, c.BaseDomain)
	}
	for _, k := range []struct{ name, value string }{
		{"api_key", c.TLS.Porkbun.APIKey},
		{"secret_api_key", c.TLS.Porkbun.SecretAPIKey},
	} {
		if k.value == "" {
			add("tls.porkbun.%s or tls.porkbun.%s_file is required and must not be empty", k.name, k.name)
		} else if strings.ContainsFunc(k.value, func(r rune) bool { return r <= ' ' || r > '~' }) {
			add("tls.porkbun.%s must not contain spaces or special characters", k.name)
		}
	}
	return errs
}

// LocalHTTP reports whether the server runs over plain HTTP, without certificates: only when the
// base domain is localhost or a name below it. Every other server manages TLS (spec 5.1).
func (c *Server) LocalHTTP() bool { return hosts.UnderBase(c.BaseDomain, "localhost") }

// CertificateNames are the certificates the server always needs: for the base domain, for production
// sites, and for public_url's host unless one of those covers it. Nil in local HTTP mode.
func (c *Server) CertificateNames() []string {
	if c.LocalHTTP() {
		return nil
	}
	names := []string{c.BaseDomain, "*." + c.BaseDomain}
	public := hosts.Normalize(c.PublicHost())
	label, below := strings.CutSuffix(public, "."+c.BaseDomain)
	if public != c.BaseDomain && (!below || strings.Contains(label, ".")) {
		names = append(names, public)
	}
	return names
}

// LogLevel is the validated log.level.
func (c *Server) LogLevel() slog.Level {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(c.Log.Level)) // validated by Load and Parse
	return lvl
}

func defaultAPIURL(f Forge) string {
	if f.Type == ForgeGitHub && f.Host == "github.com" {
		return "https://api.github.com"
	}
	t, ok := forgeTypes[f.Type]
	if !ok {
		return f.URL // invalid type, reported by validate
	}
	return f.URL + t.apiPath
}

func defaultIssuer(f Forge) string {
	if f.Type == ForgeGitHub && f.Host == "github.com" {
		return "https://token.actions.githubusercontent.com"
	}
	return f.URL + forgeTypes[f.Type].issuerPath
}

// PublicOrigin is public_url's origin the way browsers send it in the Origin header: lower case,
// without a default port or path.
func (c *Server) PublicOrigin() string {
	u := c.publicURL
	if u == nil {
		return ""
	}
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	}
	return u.Scheme + "://" + host
}

// OAuthCallbackURL is the OAuth redirect URI for logins with a forge.
func (c *Server) OAuthCallbackURL(forgeHost string) string {
	return c.PublicURL + "/auth/" + forgeHost + "/callback"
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
