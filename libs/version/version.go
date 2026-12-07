// Package version holds build information injected via -ldflags.
package version

import "runtime/debug"

// Set via -ldflags "-X github.com/forge-pages/forge-pages/libs/version.Version=…" (see the Makefile).
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// Devseed reports whether this binary was built with the devseed build tag.
// It is set to true by devseed.go, which only compiles with -tags devseed.
var Devseed = false

// Info is the machine-readable build information.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Devseed bool   `json:"devseed"`
}

// Get returns the build information, falling back to VCS info from the Go toolchain.
func Get() Info {
	info := Info{Version: Version, Commit: Commit, Date: Date, Devseed: Devseed}
	if info.Commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					info.Commit = s.Value
				case "vcs.time":
					if info.Date == "" {
						info.Date = s.Value
					}
				}
			}
		}
	}
	return info
}
