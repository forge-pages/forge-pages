package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	apiKey    = "pk1_0123456789abcdef"
	secretKey = "sk1_fedcba9876543210"
)

// managed returns a valid config for a public base domain after replacing old with new.
func managed(t *testing.T, replace ...string) string {
	t.Helper()
	yml := `
public_url: https://pages.example.com
base_domain: pages.example.com
tls:
  email: admin@example.com
  porkbun:
    zone: example.com
    api_key: ` + apiKey + `
    secret_api_key: ` + secretKey + "\n"
	for i := 0; i < len(replace); i += 2 {
		if !strings.Contains(yml, replace[i]) {
			t.Fatalf("%q is not in the config", replace[i])
		}
		yml = strings.Replace(yml, replace[i], replace[i+1], 1)
	}
	return yml
}

func TestManagedTLS(t *testing.T) {
	c, err := Parse([]byte(managed(t, "zone: example.com", "zone: ' Example.COM. '")))
	if err != nil {
		t.Fatal(err)
	}
	if c.LocalHTTP() || c.Listen != ":8080" || c.HTTPSListen != ":8443" || c.TLS.Staging {
		t.Fatalf("defaults: local %v, listen %q, https_listen %q, staging %v", c.LocalHTTP(), c.Listen, c.HTTPSListen, c.TLS.Staging)
	}
	if pb := c.TLS.Porkbun; pb.Zone != "example.com" || pb.APIKey != apiKey || pb.SecretAPIKey != secretKey {
		t.Fatalf("porkbun: %+v", pb)
	}

	for name, replace := range map[string][]string{
		"zone equals base":  {"zone: example.com", "zone: pages.example.com"},
		"staging":           {"tls:", "tls:\n  staging: true"},
		"separate API host": {"https://pages.example.com", "https://forge.example.org"},
		"public port":       {"https://pages.example.com", "https://pages.example.com:8443"},
		"lookalike of a local base": {
			"https://pages.example.com", "https://pages.localhost.example.com",
			"base_domain: pages.example.com", "base_domain: pages.localhost.example.com",
		},
	} {
		if c, err := Parse([]byte(managed(t, replace...))); err != nil || c.LocalHTTP() {
			t.Errorf("%s: local %v, %v", name, err == nil && c.LocalHTTP(), err)
		}
	}
}

func TestManagedTLSErrors(t *testing.T) {
	const base, zone, public = "base_domain: pages.example.com", "zone: example.com", "https://pages.example.com"
	_, tlsSection, _ := strings.Cut(managed(t), base+"\n")
	for name, tc := range map[string]struct {
		replace []string
		want    string
	}{
		"no tls section":           {[]string{tlsSection, ""}, "a tls section is required"},
		"empty tls section":        {[]string{tlsSection, "tls:\n"}, "tls.email is required"},
		"lookalike without tls":    {[]string{tlsSection, "", base, "base_domain: pages.localhost.example.com"}, "a tls section is required"},
		"suffix lookalike":         {[]string{tlsSection, "", base, "base_domain: notlocalhost"}, "a tls section is required"},
		"http":                     {[]string{public, "http://pages.example.com"}, "public_url must use https"},
		"IP address as API host":   {[]string{public, "https://203.0.113.10"}, "public_url must have a fully qualified host name"},
		"single-label API host":    {[]string{public, "https://localhost"}, "public_url must have a fully qualified host name"},
		"no email":                 {[]string{"admin@example.com", "''"}, "tls.email is required"},
		"bad email":                {[]string{"admin@example.com", "example.com"}, "tls.email must be a plain email address"},
		"email with a name":        {[]string{"admin@example.com", "Admin <admin@example.com>"}, "tls.email must be a plain email address"},
		"no zone":                  {[]string{zone, "zone: ''"}, "tls.porkbun.zone is required"},
		"zone below base":          {[]string{zone, "zone: x.pages.example.com"}, "or one of its parent domains"},
		"zone shares a suffix":     {[]string{zone, "zone: ample.com"}, "or one of its parent domains"},
		"base lookalike of zone":   {[]string{base, "base_domain: pages.evil-example.com"}, "or one of its parent domains"},
		"top-level domain as zone": {[]string{zone, "zone: com"}, "tls.porkbun.zone must be a domain name"},
		"zone with a wildcard":     {[]string{zone, "zone: '*.example.com'"}, "tls.porkbun.zone must be a domain name"},
		"no api key":               {[]string{"api_key: " + apiKey, "api_key: ''"}, "tls.porkbun.api_key or tls.porkbun.api_key_file is required"},
		"no secret api key":        {[]string{"secret_api_key: " + secretKey, "secret_api_key: ''"}, "tls.porkbun.secret_api_key or tls.porkbun.secret_api_key_file is required"},
		"missing key file":         {[]string{"api_key: " + apiKey, "api_key_file: /no/such/file"}, "tls.porkbun.api_key_file: open /no/such/file"},
		"key with a space":         {[]string{apiKey, "pk1_0123 456789"}, "tls.porkbun.api_key must not contain"},
		"unknown key":              {[]string{"email:", "mail:"}, "field mail is not a known setting in TLS"},
		"IP address as base":       {[]string{base, "base_domain: 203.0.113.10"}, "base_domain must be a bare host name"},
		"empty label":              {[]string{base, "base_domain: pages..example.com"}, "base_domain must be a bare host name"},
		"underscore":               {[]string{base, "base_domain: my_pages.example.com"}, "base_domain must be a bare host name"},
		"same listeners":           {[]string{"tls:", "https_listen: ':8080'\ntls:"}, "listen and https_listen must be different"},
		"no HTTPS listener":        {[]string{"tls:", "https_listen: ''\ntls:"}, "https_listen must be an address"},
		"public listener as port":  {[]string{"tls:", "listen: 8080\ntls:"}, "listen must be an address"},
		// A key in the wrong place must not end up in the logs.
		"key as tls section":     {[]string{tlsSection, "tls: " + secretKey}, "cannot unmarshal !!str into config.TLS"},
		"key as porkbun section": {[]string{tlsSection, "tls: {porkbun: " + secretKey + "}"}, "cannot unmarshal !!str into config.Porkbun"},
		"key as staging":         {[]string{"tls:", "tls:\n  staging: " + secretKey}, "cannot unmarshal !!str into bool"},
		"key as zone":            {[]string{zone, "zone: " + secretKey}, "tls.porkbun.zone must be a domain name"},
		"key as email":           {[]string{"admin@example.com", secretKey}, "tls.email must be a plain email address"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(managed(t, tc.replace...)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error mentioning %q, got %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "pk1_") || strings.Contains(err.Error(), "sk1_") {
				t.Fatalf("the error contains a key: %v", err)
			}
		})
	}
}

func TestPorkbunKeyFiles(t *testing.T) {
	dir := t.TempDir()
	key, empty := filepath.Join(dir, "key"), filepath.Join(dir, "empty")
	for path, content := range map[string]string{key: apiKey + "\n", empty: "\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Parse([]byte(managed(t, "api_key: "+apiKey, "api_key_file: "+key, "secret_api_key: "+secretKey, "secret_api_key_file: "+key)))
	if err != nil || c.TLS.Porkbun.APIKey != apiKey || c.TLS.Porkbun.SecretAPIKey != apiKey {
		t.Fatalf("keys from files: %v", err)
	}
	if _, err := Parse([]byte(managed(t, "api_key: "+apiKey, "api_key_file: "+empty))); err == nil || !strings.Contains(err.Error(), "api_key_file is required") {
		t.Fatalf("empty key file: %v", err)
	}
}

func TestLocalHTTP(t *testing.T) {
	for _, base := range []string{"localhost", "pages.localhost", "Pages.LOCALHOST."} {
		for _, public := range []string{"http://localhost:8080", "https://pages.localhost"} {
			yml := "public_url: " + public + "\nbase_domain: " + base + "\n"
			// https_listen is ignored, even if it would clash.
			c, err := Parse([]byte(yml + "https_listen: ':8080'\n"))
			if err != nil || !c.LocalHTTP() || c.CertificateNames() != nil {
				t.Errorf("%s, %s: %v", base, public, err)
			}
			for _, section := range []string{"tls:", "tls: {}", "tls: {staging: true}", "tls: {email: a@example.com}"} {
				if _, err := Parse([]byte(yml + section + "\n")); err == nil || !strings.Contains(err.Error(), "tls is not supported") {
					t.Errorf("%s with %q: %v", base, section, err)
				}
			}
		}
	}
	if _, err := Parse([]byte("public_url: http://localhost\nbase_domain: .localhost\n")); err == nil {
		t.Error("a base domain with an empty label was accepted")
	}
}

func TestCertificateNames(t *testing.T) {
	const base, wildcard = "pages.example.com", "*.pages.example.com"
	for public, want := range map[string][]string{
		"https://pages.example.com":       {base, wildcard},
		"https://pages.example.com:8443":  {base, wildcard},
		"https://api.pages.example.com":   {base, wildcard},
		"https://Forge.Example.org":       {base, wildcard, "forge.example.org"},
		"https://example.com":             {base, wildcard, "example.com"},
		"https://api.x.pages.example.com": {base, wildcard, "api.x.pages.example.com"},
		"https://evilpages.example.com":   {base, wildcard, "evilpages.example.com"},
	} {
		c, err := Parse([]byte(managed(t, "https://pages.example.com", public)))
		if err != nil {
			t.Fatal(err)
		}
		if got := c.CertificateNames(); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", public, got, want)
		}
	}
}

func FuzzZone(f *testing.F) {
	for _, s := range [][2]string{
		{"pages.example.com", "example.com"},
		{"pages.example.com", "ample.com"},
		{"evil-example.com", "example.com"},
		{"localhost", "localhost"},
		{"a.localhost", "localhost"},
		{"example.com", "com"},
		{"1.2.3.4", "3.4"},
		{"x.example.com.", "EXAMPLE.com."},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, base, zone string) {
		c := Defaults()
		c.PublicURL, c.BaseDomain = "https://forge.example.org", base
		c.TLS = TLS{Email: "a@example.com", Porkbun: Porkbun{Zone: zone, APIKey: "pk1_x", SecretAPIKey: "sk1_x"}}
		if c.finish() != nil {
			return
		}
		// Whatever is accepted must leave the zone in charge of the base domain, label by label.
		b, z := strings.Split(c.BaseDomain, "."), strings.Split(c.TLS.Porkbun.Zone, ".")
		if c.LocalHTTP() || len(z) < 2 || len(z) > len(b) || !slices.Equal(b[len(b)-len(z):], z) || slices.Contains(b, "") {
			t.Fatalf("accepted base %q with zone %q", c.BaseDomain, c.TLS.Porkbun.Zone)
		}
	})
}
