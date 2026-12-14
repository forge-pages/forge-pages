// Package hosts builds and parses the host names sites are served under (ADR-0003): production at
// <name>.<base domain> and previews at pr-<n>--<name>.<base domain>. Both are one level below the base
// domain, so a single *.<base domain> wildcard certificate covers every site.
package hosts

import (
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// Kind classifies a request host.
type Kind int

const (
	Other      Kind = iota // not under the base domain
	Base                   // the base domain itself
	Production             // <name>.<base>
	Preview                // pr-<n>--<name>.<base>
	Invalid                // under the base domain but not a valid site host
)

const (
	previewPrefix    = "pr-"
	previewSeparator = "--"
)

// previewHost matches the label of a preview host, "pr-<n>--<name>". The digits end at the first
// "--", so names may contain "--" themselves.
var previewHost = regexp.MustCompile(`^` + previewPrefix + `([1-9][0-9]{0,9})` + previewSeparator + `(.+)$`)

// previewPrefixRe matches names that would be read as a preview host.
var previewPrefixRe = regexp.MustCompile(`^` + previewPrefix + `[0-9]+` + previewSeparator)

// Site returns the host of a project's production (pr=0) or of one of its previews.
func Site(name string, pr int, base string) string {
	if pr > 0 {
		name = previewPrefix + strconv.Itoa(pr) + previewSeparator + name
	}
	return name + "." + base
}

// LooksLikePreview reports whether a project name starts like a preview host label
// ("pr-<digits>--"). Such names are reserved: their production host would be read as a preview.
func LooksLikePreview(name string) bool { return previewPrefixRe.MatchString(name) }

// UnderBase reports whether host is the base domain or one of its subdomains.
func UnderBase(host, base string) bool {
	return host == base || strings.HasSuffix(host, "."+base)
}

// Normalize lowercases a host and strips the port and a trailing dot.
func Normalize(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(h, ".")
}

// Parse classifies a normalized host relative to the base domain. name and pr are set for
// Production and Preview hosts.
func Parse(host, base string) (kind Kind, name string, pr int) {
	if host == base {
		return Base, "", 0
	}
	sub, ok := strings.CutSuffix(host, "."+base)
	if !ok || sub == "" {
		return Other, "", 0
	}
	if strings.Contains(sub, ".") || !repoconfig.ValidLabel(sub) {
		return Invalid, "", 0
	}
	if m := previewHost.FindStringSubmatch(sub); m != nil {
		if !repoconfig.ValidLabel(m[2]) {
			return Invalid, "", 0
		}
		n, _ := strconv.Atoi(m[1])
		return Preview, m[2], n
	}
	if LooksLikePreview(sub) { // pr-0--x, pr-01--x: never a site
		return Invalid, "", 0
	}
	return Production, sub, 0
}
