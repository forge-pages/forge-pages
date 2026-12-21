package server_test

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
)

// TestPlaywright communicates only over the test subprocess pipes. No test
// control handlers, credentials or control listener exist in the application.
func TestPlaywright(t *testing.T) {
	var e *env
	var alice string
	switch os.Getenv("FP_PLAYWRIGHT") {
	case "password":
		e, alice = protectedSetup(t)
		e.putAccess(alice, apitypes.ProjectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "correct horse battery"})
	case "private":
		e = newEnv(t, "")
		alice = e.mustLogin("alice", "")
		e.enable(alice, "fakeforge/acme")
		const domain = "docs.example.org"
		e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domain: domain}}, site{"index.html": "docs"})
		e.mustDeploy(e.mint("acme/docs", pr(3)), apitypes.DeployRequest{}, site{"index.html": "pr3"})
		e.dns.setCNAME(domain, docs)
		var st apitypes.DomainStatus
		e.must(e.call(http.MethodPost, "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
		e.dns.setTXT(st.Domains[0].TXTRecord, st.Domains[0].TXTValue)
		e.must(e.call(http.MethodPost, "/api/v1/projects/docs/domain/recheck", alice, nil, &st))
		if !st.Domains[0].Verified {
			t.Fatalf("custom domain not verified: %+v", st.Domains)
		}
		e.putAccess(alice, apitypes.ProjectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
		e.putAccess(alice, apitypes.ProjectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})

	case "domains":
		e = newEnv(t, "web: {enabled: true}")
		alice = e.mustLogin("alice", "")
		e.enable(alice, "fakeforge/acme")
		e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{Config: repoconfig.Repo{Domains: []string{"docs.example.org", "other.example.org"}}}, site{"index.html": "docs"})
	case "variety":
		e, alice = varietySetup(t) // see varietySetup for the accounts, namespaces and projects
	case "enabled":
		e = newEnv(t, "web: {enabled: true}")
	case "disabled":
		e = newEnv(t, "web: {enabled: false}")
	default:
		t.Skip("run with Playwright")
	}
	fmt.Println("READY", e.url, e.siteURL(docs), e.siteURL("pr-3."+docs))
	commands := bufio.NewScanner(os.Stdin)
	for commands.Scan() {
		switch commands.Text() {
		case "verify":
			var st apitypes.DomainStatus
			e.must(e.call(http.MethodGet, "/api/v1/projects/docs/domain", alice, nil, &st))
			for _, domain := range st.Domains {
				if domain.Domain == "docs.example.org" {
					e.dns.setCNAME(domain.Domain, docs)
					e.dns.setTXT(domain.TXTRecord, domain.TXTValue)
				}
			}
		case "deploy":
			for _, body := range []string{"first", "second"} {
				e.mustDeploy(e.mint("acme/docs", main), apitypes.DeployRequest{}, site{"index.html": body})
			}
			e.mustDeploy(e.mint("acme/docs", pr(3)), apitypes.DeployRequest{}, site{"index.html": "preview"})
		case "week":
			e.clock.Advance(7*24*time.Hour + time.Minute)
		case "expire":
			e.clock.Advance(11 * time.Minute)
		case "password":
			e.putAccess(alice, apitypes.ProjectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "preview password"})
		case "private":
			e.putAccess(alice, apitypes.ProjectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
		case "anonymous":
			if code, _ := e.body(docs, "/"); code != http.StatusUnauthorized {
				t.Fatal(code)
			}
		default:
			t.Fatal("unknown fixture command")
		}
		fmt.Println("OK")
	}
	if err := commands.Err(); err != nil {
		t.Fatal(err)
	}
}
