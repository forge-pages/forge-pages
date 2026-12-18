package server_test

import (
	"sync"
	"testing"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// domainCerts are the custom domains with a usable certificate.
type domainCerts struct{ sync.Map }

func (c *domainCerts) Ready(domain string) bool { _, ok := c.Load(domain); return ok }
func (c *domainCerts) Changed()                 {}

// Every place that reports the production URL agrees with what the hosts serve.
func TestProductionURLFollowsTheReadyPrimary(t *testing.T) {
	m := newMultiDomainEnv(t, "")
	certs := &domainCerts{}
	m.srv.Domains.TLS = certs
	list := []string{"old.com", "www.old.com"}
	m.deployDomains(list...)
	standard := m.siteURL(docs)

	// check deploys, so a step also holds when the same list is deployed again.
	check := func(step, url, primary string) {
		t.Helper()
		if res := m.deployDomains(list...); res.URL != url {
			t.Errorf("%s: deploy URL = %q, want %q", step, res.URL, url)
		}
		var p apitypes.Project
		m.must(m.call("GET", "/api/v1/projects/docs", m.alice, nil, &p))
		var all []apitypes.Project
		m.must(m.call("GET", "/api/v1/projects", m.alice, nil, &all))
		if p.URL != url || len(all) != 1 || all[0].URL != url {
			t.Errorf("%s: project URL = %q, in the list %+v, want %q", step, p.URL, all, url)
		}
		for _, ds := range [][]apitypes.Domain{p.Domains, m.domains()} {
			for _, d := range ds {
				if d.Primary != (d.Domain == primary) {
					t.Errorf("%s: %s primary = %v, want %s", step, d.Domain, d.Primary, primary)
				}
			}
		}
		var rb apitypes.RollbackResult
		m.must(m.call("POST", "/api/v1/projects/docs/rollback", m.alice, nil, &rb))
		if rb.URL != url {
			t.Errorf("%s: rollback URL = %q, want %q", step, rb.URL, url)
		}
		if code, body := m.body(docs, "/"); code != 200 || body != "docs" {
			t.Errorf("%s: standard host: %d %q", step, code, body)
		}
	}

	m.verify("old.com")
	m.verify("www.old.com")
	check("certificates pending", standard, "old.com")
	if code, _ := m.body("old.com", "/"); code != 404 {
		t.Errorf("a domain without a certificate serves: %d", code)
	}
	certs.Store("old.com", true)
	certs.Store("www.old.com", true)
	check("ready", "http://old.com", "old.com")

	list = []string{"new.com", "old.com", "www.old.com"}
	check("new primary not verified", "http://old.com", "old.com")
	m.verify("new.com")
	check("new primary without a certificate", "http://old.com", "old.com")
	if loc := m.get("www.old.com", "/a?b=c").Header.Get("Location"); loc != "http://old.com/a?b=c" {
		t.Errorf("www redirects to %q during the change", loc)
	}
	certs.Store("new.com", true)
	check("new primary ready", "http://new.com", "new.com")
	if loc := m.get("old.com", "/a?b=c").Header.Get("Location"); loc != "http://new.com/a?b=c" {
		t.Errorf("the previous primary redirects to %q", loc)
	}
	certs.Delete("new.com")
	check("new primary expired", standard, "new.com")
	certs.Store("new.com", true)
	check("recovered", "http://new.com", "new.com")

	list = []string{"old.com"}
	check("new primary removed", "http://old.com", "old.com")
	if code, _ := m.body("new.com", "/"); code != 404 {
		t.Errorf("a removed domain serves: %d", code)
	}
}
