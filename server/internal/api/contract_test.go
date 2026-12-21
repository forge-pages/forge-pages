package api

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Check both directions so an added handler or a stale operation fails CI.
func TestContractRoutes(t *testing.T) {
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var contract struct {
		Paths map[string]map[string]struct {
			ID string `yaml:"operationId"`
		}
	}
	if err := yaml.Unmarshal(read("../../../openapi/forge-pages.yaml"), &contract); err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, m := range regexp.MustCompile(`HandleFunc\("((?:GET|DELETE|PUT|POST|PATCH) [^"]+)"`).FindAllStringSubmatch(string(read("api.go")), -1) {
		if m[1] != "GET /{$}" {
			routes[strings.ReplaceAll(m[1], "...", "")] = true
		}
	}
	routes["GET "+apitypes.ViewerSessionPath] = true
	routes["POST "+apitypes.ViewerLogoutPath] = true
	for _, m := range regexp.MustCompile(`HandleFunc\("(GET|POST) "\+api\+"([^"]+)"`).FindAllStringSubmatch(string(read("../viewer/central.go")), -1) {
		routes[m[1]+" "+apitypes.ViewerAPIPrefix+m[2]] = true
	}
	ids := map[string]bool{}
	for path, methods := range contract.Paths {
		for method, op := range methods {
			key := strings.ToUpper(method) + " " + path
			if op.ID == "" || ids[op.ID] || !routes[key] {
				t.Errorf("unmatched or duplicate operation %s (%s)", key, op.ID)
			}
			ids[op.ID] = true
			delete(routes, key)
		}
	}
	for k := range routes {
		t.Errorf("undocumented route %s", k)
	}
}
