package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const minimal = `
public_url: https://pages.example.com/
base_domain: Pages.Example.com.
tls:
  email: admin@example.com
  porkbun:
    zone: Example.com.
    api_key: pk1_test
    secret_api_key: sk1_test
forges:
  - host: github.com
    type: github
`

// local needs no tls section.
const local = "public_url: https://x.org\nbase_domain: x.localhost\n"

func TestParseDefaults(t *testing.T) {
	c, err := Parse([]byte(minimal))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Web.Enabled {
		t.Fatal("management dashboard should be enabled by default")
	}
	if c.PublicURL != "https://pages.example.com" || c.BaseDomain != "pages.example.com" {
		t.Fatalf("normalisation: %q %q", c.PublicURL, c.BaseDomain)
	}
	if c.OIDC.Audience != "https://pages.example.com" {
		t.Fatalf("audience defaults to public_url, got %q", c.OIDC.Audience)
	}
	f, ok := forgeByHost(c, "github.com")
	if !ok || f.APIURL != "https://api.github.com" || f.OIDCIssuer != "https://token.actions.githubusercontent.com" {
		t.Fatalf("github defaults: %+v", f)
	}
	if f.LoginEnabled() {
		t.Fatal("login without an OAuth app")
	}
	if c.Production.KeepDeployments != 3 || c.Previews.TTL.D() != 14*24*time.Hour || c.Limits.MaxUploadSize != 500<<20 {
		t.Fatalf("defaults: %+v %+v %+v", c.Production, c.Previews, c.Limits)
	}
	if c.Domains.MaxPerProject != 5 || c.Domains.RecheckInterval.D() != 6*time.Hour || c.Domains.DetachAfter.D() != 7*24*time.Hour {
		t.Fatalf("domain defaults: %+v", c.Domains)
	}
	if c.SiteURL("docs.pages.example.com") != "https://docs.pages.example.com" {
		t.Fatalf("SiteURL %q", c.SiteURL("docs.pages.example.com"))
	}
}

func FuzzDomainLimit(f *testing.F) {
	for _, limit := range []int{-1, 0, 1, 5} {
		f.Add(limit)
	}
	f.Fuzz(func(t *testing.T, limit int) {
		cfg, err := Parse([]byte(minimal + "domains:\n  max_per_project: " + strconv.Itoa(limit)))
		if limit < 1 {
			if err == nil || !strings.Contains(err.Error(), "domains.max_per_project") {
				t.Fatalf("limit %d: expected validation error, got %v", limit, err)
			}
		} else if err != nil || cfg.Domains.MaxPerProject != limit {
			t.Fatalf("limit %d did not round-trip: %v", limit, err)
		}
	})
}

func TestTrustedProxies(t *testing.T) {
	c, err := Parse([]byte(minimal + "access:\n  trusted_proxies: [127.0.0.1, 10.1.2.3/8, \"::1\", \"::ffff:192.0.2.1\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range c.TrustedProxies() {
		got = append(got, p.String())
	}
	if want := "127.0.0.1/32 10.0.0.0/8 ::1/128 192.0.2.1/32"; strings.Join(got, " ") != want {
		t.Fatalf("trusted proxies %v, want %s", got, want)
	}
}

func TestParseErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown key":        {minimal + "colour: blue\n", "field colour is not a known setting"},
		"unknown nested key": {minimal + "limits:\n  max_size: 1\n", "field max_size is not a known setting in Limits"},
		"bad log level":      {minimal + "log:\n  level: loud\n", "log.level"},
		"no public_url":      {"base_domain: x.org\n", "public_url"},
		"bad base_domain":    {"public_url: https://x.org\nbase_domain: https://x.org\n", "base_domain"},
		"unknown forge":      {local + "forges:\n  - host: x\n    type: svn\n", "svn"},
		"duplicate forge":    {minimal + "  - host: github.com\n    type: github\n", "github.com"},
		"oauth without key":  {local + "forges:\n  - host: github.com\n    type: github\n    oauth: {client_id: a, client_secret: b}\n", "encryption_key"},
		"bad duration":       {minimal + "previews:\n  ttl: soon\n", "soon"},
		"no custom domains":  {minimal + "domains:\n  max_per_project: 0\n", "domains.max_per_project must be at least 1"},
		"bad trusted proxy":  {minimal + "access:\n  trusted_proxies: [caddy]\n", "access.trusted_proxies"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

func TestForgeTypeDefaults(t *testing.T) {
	yml := local + "forges:\n" +
		"  - {host: ghe.corp, type: github}\n" +
		"  - {host: gitlab.com, type: gitlab}\n" +
		"  - {host: codeberg.org, type: forgejo}\n" +
		"  - {host: gitea.io, type: gitea}\n" +
		"  - {host: fake.test, type: fake, url: http://fake.test:8080/}\n"
	c, err := Parse([]byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]struct {
		api, issuer string
		device      bool
	}{
		"ghe.corp":     {"https://ghe.corp/api/v3", "https://ghe.corp/_services/token", true},
		"gitlab.com":   {"https://gitlab.com/api/v4", "https://gitlab.com", true},
		"codeberg.org": {"https://codeberg.org/api/v1", "https://codeberg.org/api/actions", false},
		"gitea.io":     {"https://gitea.io/api/v1", "https://gitea.io/api/actions", false},
		"fake.test":    {"http://fake.test:8080/api/v3", "http://fake.test:8080", true},
	} {
		f, ok := forgeByHost(c, host)
		if !ok || f.APIURL != want.api || f.OIDCIssuer != want.issuer || f.DeviceFlowEnabled() != want.device {
			t.Errorf("%s: api %q issuer %q device flow %v, want %+v", host, f.APIURL, f.OIDCIssuer, f.DeviceFlowEnabled(), want)
		}
	}
}

func TestLogLevel(t *testing.T) {
	c, err := Parse([]byte(minimal + "log:\n  level: WARN\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.LogLevel() != slog.LevelWarn {
		t.Fatalf("log level %v", c.LogLevel())
	}
}

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yml")
	secret := filepath.Join(dir, "key")
	if err := os.WriteFile(secret, []byte("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yml := minimal + "    oauth:\n      client_id: ${GH_CLIENT_ID}\n      client_secret: ${GH_SECRET:-fallback}\n"
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CLIENT_ID", "Iv1.abc")
	t.Setenv("FORGE_PAGES_ENCRYPTION_KEY_FILE", secret)
	t.Setenv("FORGE_PAGES_DATA_DIR", "/srv/pages")
	t.Setenv("FORGE_PAGES_PREVIEWS_TTL", "7d")
	t.Setenv("FORGE_PAGES_LIMITS_MAX_UPLOAD_SIZE", "1GiB")
	t.Setenv("FORGE_PAGES_DOMAINS_SERVER_ADDRESSES", "203.0.113.1, 2001:db8::1")
	t.Setenv("FORGE_PAGES_WEB_ENABLED", "false")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Web.Enabled {
		t.Fatal("FORGE_PAGES_WEB_ENABLED=false should disable management")
	}
	f, _ := forgeByHost(c, "github.com")
	if f.OAuth.ClientID != "Iv1.abc" || f.OAuth.ClientSecret != "fallback" {
		t.Fatalf("expansion: %+v", f.OAuth)
	}
	if len(c.EncryptionKeyBytes()) != 32 || c.DataDir != "/srv/pages" || c.Previews.TTL.D() != 7*24*time.Hour ||
		c.Limits.MaxUploadSize != 1<<30 || len(c.Domains.ServerAddresses) != 2 {
		t.Fatalf("env overrides: %+v", c)
	}

	// Unset variables without a default are an error, not an empty string.
	if err := os.WriteFile(path, []byte(minimal+"    oauth:\n      client_id: ${NOPE_NOT_SET}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "NOPE_NOT_SET") {
		t.Fatalf("want an unset-variable error, got %v", err)
	}

	// Env-only configuration.
	t.Setenv("FORGE_PAGES_PUBLIC_URL", "https://p.example.org")
	t.Setenv("FORGE_PAGES_BASE_DOMAIN", "p.example.org")
	t.Setenv("FORGE_PAGES_HTTPS_LISTEN", ":9443")
	t.Setenv("FORGE_PAGES_TLS_EMAIL", "admin@example.org")
	t.Setenv("FORGE_PAGES_TLS_STAGING", "true")
	t.Setenv("FORGE_PAGES_TLS_PORKBUN_ZONE", "example.org")
	t.Setenv("FORGE_PAGES_TLS_PORKBUN_API_KEY", "pk1_env")
	t.Setenv("FORGE_PAGES_TLS_PORKBUN_SECRET_API_KEY_FILE", secret)
	c, err = Load("")
	if err != nil {
		t.Fatalf("env-only config: %v", err)
	}
	if c.HTTPSListen != ":9443" || !c.TLS.Staging || c.TLS.Porkbun.APIKey != "pk1_env" || !strings.HasPrefix(c.TLS.Porkbun.SecretAPIKey, "MDEy") {
		t.Fatalf("TLS from env: %q %+v", c.HTTPSListen, c.TLS)
	}

	// TLS settings from the environment are a tls section too.
	t.Setenv("FORGE_PAGES_BASE_DOMAIN", "pages.localhost")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "tls is not supported") {
		t.Fatalf("TLS settings with a local base domain: %v", err)
	}
}

func TestUnits(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "1d12h": 36 * time.Hour, "90m": 90 * time.Minute, "10s": 10 * time.Second} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "d", "-1d", "1x"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q) should fail", bad)
		}
	}
	for in, want := range map[string]int64{"500MiB": 500 << 20, "2GiB": 2 << 30, "100": 100, "10KiB": 10 << 10, "1MB": 1_000_000} {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("ParseByteSize(%q) = %v, %v", in, got, err)
		}
	}
}

func TestExpandEnvSkipsComments(t *testing.T) {
	lookup := func(k string) (string, bool) {
		if k == "SET" {
			return "value", true
		}
		return "", false
	}
	in := "# ${VAR} references are expanded\na: ${SET} # not ${THIS}\nb: \"x # ${SET}\"\nc: ${UNSET:-d}\n"
	out, err := expandEnv([]byte(in), lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := "# ${VAR} references are expanded\na: value # not ${THIS}\nb: \"x # value\"\nc: d\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if _, err := expandEnv([]byte("a: ${UNSET}\n"), lookup); err == nil {
		t.Fatal("unset variable accepted")
	}
}

func forgeByHost(c *Server, host string) (Forge, bool) {
	for _, f := range c.Forges {
		if f.Host == host {
			return f, true
		}
	}
	return Forge{}, false
}

// Browsers send a lower-case origin without the default port, whatever public_url says.
func TestPublicOrigin(t *testing.T) {
	for public, want := range map[string]string{
		"https://pages.example.com":         "https://pages.example.com",
		"https://Pages.Example.com:443":     "https://pages.example.com",
		"https://pages.example.com:8443/":   "https://pages.example.com:8443",
		"http://pages.localhost:8080":       "http://pages.localhost:8080",
		"http://pages.localhost:80/control": "http://pages.localhost",
	} {
		c := &Server{PublicURL: public}
		c.normalize()
		if got := c.PublicOrigin(); got != want {
			t.Errorf("%s: origin %q, want %q", public, got, want)
		}
	}
}
