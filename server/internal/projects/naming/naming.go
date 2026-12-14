// Package naming derives and validates project names (spec 4.2).
package naming

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/hosts"
)

// MaxLen leaves room for the preview prefix "pr-<n>--" within the DNS label limit.
const MaxLen = repoconfig.MaxNameLen

var reserved = map[string]bool{
	"api": true, "www": true, "admin": true, "auth": true, "login": true, "static": true,
	"assets": true, "status": true, "mail": true, "smtp": true, "ftp": true, "localhost": true,
	"forge-pages": true, "pages": true, "docs-forge-pages-internal": true, "metrics": true, "tls": true,
}

// Defaults returns the default project names for a repo, in order of preference: "<repo>", then
// "<repo>-<owner path, innermost first>" for when the short name is taken or reserved.
// forgeHost is only used for the hash of over-long names.
func Defaults(forgeHost, repoPath string) []string {
	segs := strings.Split(strings.Trim(repoPath, "/"), "/")
	parts := []string{segs[len(segs)-1]}
	for i := len(segs) - 2; i >= 0; i-- {
		parts = append(parts, segs[i])
	}
	short, qualified := label(forgeHost, repoPath, parts[:1]), label(forgeHost, repoPath, parts)
	if short == qualified {
		return []string{short}
	}
	return []string{short, qualified}
}

// label joins parts into a DNS label, hashing over-long names.
func label(forgeHost, repoPath string, parts []string) string {
	name := Normalize(strings.Join(parts, "-"))
	if name == "" {
		name = "p"
	}
	if len(name) > MaxLen {
		sum := sha256.Sum256([]byte(strings.ToLower(forgeHost + "/" + strings.Trim(repoPath, "/"))))
		name = strings.TrimRight(name[:MaxLen-7], "-") + "-" + hex.EncodeToString(sum[:])[:6]
	}
	return name
}

// Normalize lowercases s, maps characters outside [a-z0-9-] to '-', collapses runs of '-'
// and trims leading/trailing '-'.
func Normalize(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if !ok {
			if !lastDash {
				b.WriteByte('-')
			}
			lastDash = true
			continue
		}
		b.WriteRune(r)
		lastDash = false
	}
	return strings.Trim(b.String(), "-")
}

// Validate checks a (default or configured) project name.
func Validate(name string) error {
	if !repoconfig.ValidLabel(name) || len(name) > MaxLen {
		return fmt.Errorf("project name %q must be a DNS label: lowercase letters, digits and '-', at most %d characters", name, MaxLen)
	}
	if IsReserved(name) {
		return fmt.Errorf("project name %q is reserved", name)
	}
	return nil
}

// IsReserved reports whether a name can't be used for projects.
func IsReserved(name string) bool {
	return reserved[name] || strings.HasPrefix(name, "_") || strings.HasPrefix(name, "xn--") || hosts.LooksLikePreview(name)
}
