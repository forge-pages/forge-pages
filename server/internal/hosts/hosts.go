// Package hosts builds and parses the host names sites are served under (ADR-0003): production at
// <name>.<base domain> and previews at pr-<n>.<name>.<base domain>.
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
	Preview                // pr-<n>.<name>.<base>
	Invalid                // under the base domain but not a valid site host
)

const previewPrefix = "pr-"

var previewLabel = regexp.MustCompile(`^` + previewPrefix + `([1-9][0-9]{0,9})$`)

// PreviewLabel returns the host label of preview n, "pr-<n>".
func PreviewLabel(n int) string { return previewPrefix + strconv.Itoa(n) }

// Site returns the host of a project's production (pr=0) or of one of its previews.
func Site(name string, pr int, base string) string {
	host := name + "." + base
	if pr > 0 {
		host = PreviewLabel(pr) + "." + host
	}
	return host
}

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
	labels := strings.Split(sub, ".")
	switch len(labels) {
	case 1:
		if repoconfig.ValidLabel(labels[0]) {
			return Production, labels[0], 0
		}
	case 2:
		if m := previewLabel.FindStringSubmatch(labels[0]); m != nil && repoconfig.ValidLabel(labels[1]) {
			n, _ := strconv.Atoi(m[1])
			return Preview, labels[1], n
		}
	}
	return Invalid, "", 0
}
