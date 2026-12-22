package accounts

import (
	"regexp"
	"strings"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

// Kinds of session (sessions.client). A browser session's token only works as a cookie.
const (
	ClientCLI     = "cli"
	ClientBrowser = "browser"
)

const cliName = "forge-pages CLI"

var (
	cliAgent = regexp.MustCompile(`^forge-pages/v?([0-9A-Za-z.+-]{1,64})$`)
	semver   = regexp.MustCompile(`^\d+\.\d+`)
	// Browsers by the product they add to the User-Agent. Most also claim to be Chrome or Safari, so
	// those come last.
	browserAgents = []struct {
		name  string
		agent *regexp.Regexp
	}{
		{"Edge", regexp.MustCompile(`\bEdg(?:e|A|iOS)?/(\d{1,5}(?:\.\d{1,5})?)`)},
		{"Opera", regexp.MustCompile(`\b(?:OPR|OPT)/(\d{1,5}(?:\.\d{1,5})?)`)},
		{"Samsung Internet", regexp.MustCompile(`\bSamsungBrowser/(\d{1,5}(?:\.\d{1,5})?)`)},
		{"Firefox", regexp.MustCompile(`\b(?:Firefox|FxiOS)/(\d{1,5}(?:\.\d{1,5})?)`)},
		{"Chrome", regexp.MustCompile(`(?:Chrome|CriOS)/(\d{1,5}(?:\.\d{1,5})?)`)},
		{"Safari", regexp.MustCompile(`\bVersion/(\d{1,5}(?:\.\d{1,5})?).* Safari/`)},
	}
	mobileAgent = regexp.MustCompile(`Mobi|Android|iPhone|iPad`)
)

// clientName describes the client behind a User-Agent, for example "Chrome 143 on desktop" or
// "forge-pages CLI v0.6.0"; "" when it isn't one this kind of session comes from. The header is only
// a hint: it names a session and never decides anything.
func clientName(kind, userAgent string) string {
	if kind == ClientCLI {
		m := cliAgent.FindStringSubmatch(userAgent)
		switch {
		case m == nil:
			return ""
		case semver.MatchString(m[1]):
			return cliName + " v" + m[1]
		default:
			return cliName + " " + m[1] // a development build
		}
	}
	for _, b := range browserAgents {
		if m := b.agent.FindStringSubmatch(userAgent); m != nil {
			device := "desktop"
			if mobileAgent.MatchString(userAgent) {
				device = "mobile"
			}
			return b.name + " " + strings.TrimSuffix(m[1], ".0") + " on " + device
		}
	}
	return ""
}

// ClientName is what to call a session's client.
func ClientName(s db.Session) string {
	switch {
	case s.ClientName != "":
		return s.ClientName
	case s.Client == ClientBrowser:
		return "Browser"
	default:
		return cliName
	}
}
