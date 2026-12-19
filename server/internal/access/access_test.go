package access

import (
	"testing"

	"github.com/forge-pages/forge-pages/server/internal/store/db"
)

func TestResolve(t *testing.T) {
	row := func(target string, n int64, mode, rev string) db.AccessPolicy {
		return db.AccessPolicy{Target: target, PreviewNumber: n, Mode: mode, Revision: rev}
	}
	prod := row(TargetProduction, 0, Private, "p")
	previews := row(TargetPreviews, 0, Password, "d")
	pr3 := row(TargetPreview, 3, Public, "o")
	d := Defaults{Production: Public, Previews: Private}
	for _, tt := range []struct {
		name    string
		rows    []db.AccessPolicy
		preview int
		mode    string
		source  string
		key     string
	}{
		{"production default", nil, 0, Public, SourceServer, "s:S:production:public"},
		{"preview default", nil, 3, Private, SourceServer, "s:S:previews:private"},
		{"production row", []db.AccessPolicy{prod, previews}, 0, Private, SourceProject, "r:p"},
		{"project preview default", []db.AccessPolicy{prod, previews}, 3, Password, SourceProject, "r:d"},
		{"override wins", []db.AccessPolicy{prod, previews, pr3}, 3, Public, SourcePreview, "r:o"},
		{"other PR", []db.AccessPolicy{prod, previews, pr3}, 4, Password, SourceProject, "r:d"},
		{"previews never inherit production", []db.AccessPolicy{prod}, 4, Private, SourceServer, "s:S:previews:private"},
	} {
		p := Resolve(d, tt.rows, tt.preview)
		if p.Mode != tt.mode || p.Source != tt.source || p.Key("S") != tt.key {
			t.Errorf("%s: %s/%s/%s, want %s/%s/%s", tt.name, p.Mode, p.Source, p.Key("S"), tt.mode, tt.source, tt.key)
		}
	}
	// A server default's key changes with the mode, so changing it revokes its grants.
	if a, b := Resolve(Defaults{Production: Public}, nil, 0).Key("S"), Resolve(Defaults{Production: Private}, nil, 0).Key("S"); a == b {
		t.Fatal("server default keys don't include the mode")
	}
}
