// Package devseed seeds accounts, identities, sessions, namespaces and invites from the
// `devseed:` section of the server config. The seeding code only exists in binaries built with
// -tags devseed (dev, e2e and the action self-test); release builds reject the section.
package devseed

import (
	"context"
	"log/slog"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/server/internal/store"
)

// Apply is set by devseed_enabled.go (build tag devseed). It is nil in release builds.
var Apply func(ctx context.Context, st *store.Store, section *yaml.Node, log *slog.Logger) error

// Seed is the devseed section.
type Seed struct {
	Accounts []struct {
		Name       string `yaml:"name"`
		Role       string `yaml:"role"`
		Identities []struct {
			Forge    string `yaml:"forge"`
			UserID   string `yaml:"user_id"`
			Username string `yaml:"username"`
		} `yaml:"identities"`
		// Sessions are fixed session tokens (fps_…) so scripts can use the API without logging in.
		Sessions        []string `yaml:"sessions"`
		ExpiringSession bool     `yaml:"expiring_session"`
	} `yaml:"accounts"`
	Namespaces []struct {
		Forge string `yaml:"forge"`
		ID    string `yaml:"id"`
		Path  string `yaml:"path"`
		Kind  string `yaml:"kind"`
		// Members are seeded identities, as <forge>/<username>.
		Members []string `yaml:"members"`
	} `yaml:"namespaces"`
	Projects []struct {
		Forge       string `yaml:"forge"`
		ID          string `yaml:"id"`
		Name        string `yaml:"name"`
		Namespace   string `yaml:"namespace"`
		NamespaceID string `yaml:"namespace_id"`
		PendingPR   int64  `yaml:"pending_pr"`
		// ProductionAccess is "private" for a private production; passwords need the CLI or API.
		ProductionAccess string `yaml:"production_access"`
	} `yaml:"projects"`
	Invites []struct {
		Code string `yaml:"code"`
		Role string `yaml:"role"`
	} `yaml:"invites"`
}
