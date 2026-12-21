package server_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/forge-pages/forge-pages/dev/cdp"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/repoconfig"
	"github.com/forge-pages/forge-pages/server/internal/viewerui"
)

// The viewer sign-in flows in a real headless Chrome against the real server and the embedded viewer
// UI: what users see, CSP and SRI as the browser enforces them, cookies across hosts, and the forge
// OAuth round trip. They need a built UI (make web) and Chrome; without either they skip, unless
// BROWSER_REQUIRE=1 (CI) makes that a failure.

const waitTimeout = 15 * time.Second

type chrome struct {
	t *testing.T
	b *cdp.Browser
}

func requireBrowser(t *testing.T) string {
	t.Helper()
	required := os.Getenv("BROWSER_REQUIRE") == "1"
	skip := t.Skipf
	if required {
		skip = t.Fatalf
	}
	if testing.Short() && !required {
		t.Skip("browser test skipped in -short mode")
	}
	if !viewerui.Built() {
		skip("the viewer UI is not built (make web)")
	}
	path, ok := cdp.Find()
	if !ok {
		skip("no Chrome or Chromium found (set FORGE_PAGES_CHROME)")
	}
	return path
}

func (e *env) chrome(hostRules map[string]string) *chrome {
	e.t.Helper()
	path := requireBrowser(e.t)
	b, err := cdp.Launch(context.Background(), path, cdp.Options{HostRules: hostRules})
	if err != nil {
		e.t.Fatal(err)
	}
	c := &chrome{t: e.t, b: b}
	e.t.Cleanup(func() {
		// Every page must have loaded and run without exceptions, console errors or CSP violations.
		for _, p := range b.Problems() {
			e.t.Errorf("browser: %s", p)
		}
		b.Close()
	})
	return c
}

func (c *chrome) open(rawURL string) {
	c.t.Helper()
	if err := c.b.Navigate(rawURL); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chrome) eval(expr string, out any) {
	c.t.Helper()
	if err := c.b.Eval(expr, out); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chrome) text() string {
	var s string
	_ = c.b.Eval("document.body ? document.body.innerText : ''", &s)
	return s
}

func (c *chrome) url() string {
	var s string
	_ = c.b.Eval("location.href", &s)
	return s
}

// waitText waits until the page shows every part.
func (c *chrome) waitText(parts ...string) {
	c.t.Helper()
	var conds []string
	for _, p := range parts {
		conds = append(conds, "document.body && document.body.innerText.includes("+cdp.Quote(p)+")")
	}
	if err := c.b.WaitFor(strings.Join(conds, " && "), waitTimeout); err != nil {
		c.t.Fatalf("page %s lacks %q: %v\n%s", c.url(), parts, err, c.text())
	}
}

// waitURL waits until the page's URL is want.
func (c *chrome) waitURL(want string) {
	c.t.Helper()
	if err := c.b.WaitFor("location.href === "+cdp.Quote(want), waitTimeout); err != nil {
		c.t.Fatalf("at %s, want %s\n%s", c.url(), want, c.text())
	}
}

// click clicks the enabled button or link whose text contains label.
func (c *chrome) click(label string) {
	c.t.Helper()
	find := `[...document.querySelectorAll('button, a')].find(el => !el.disabled && el.textContent.includes(` + cdp.Quote(label) + `))`
	if err := c.b.WaitFor(find, waitTimeout); err != nil {
		c.t.Fatalf("no %q to click on %s:\n%s", label, c.url(), c.text())
	}
	c.eval(find+".click()", nil)
}

// typePassword enters a password like a user, so Angular sees the input event.
func (c *chrome) typePassword(value string) {
	c.t.Helper()
	sel := `document.querySelector('input[type=password]')`
	if err := c.b.WaitFor(sel, waitTimeout); err != nil {
		c.t.Fatalf("no password field on %s:\n%s", c.url(), c.text())
	}
	c.eval(`(() => { const i = `+sel+`; i.focus(); i.value = `+cdp.Quote(value)+`; i.dispatchEvent(new Event('input', {bubbles: true})); })()`, nil)
}

func (c *chrome) submitPassword(value string) {
	c.t.Helper()
	c.typePassword(value)
	c.click("Continue")
}

// approveAs picks a user on the fake forge's authorize page.
func (c *chrome) approveAs(user string) {
	c.t.Helper()
	c.waitText("wants to sign you in")
	c.click(user)
}

// The password flow: wrong and right passwords, the original path kept, a session that outlives
// reloads and ends on expiry, a mode change while the page is open, an expired sign-in link, and
// logout.
func TestBrowserPassword(t *testing.T) {
	e, alice := protectedSetup(t)
	e.putAccess(alice, apitypes.ProjectProductionAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "correct horse battery"})
	c := e.chrome(nil)

	c.open(e.siteURL(docs) + "/a/?x=1")
	c.waitText("Enter the password", docs)
	var noInline bool
	c.eval(`[...document.scripts].every(s => s.src && s.integrity)`, &noInline)
	if !noInline {
		t.Fatal("the sign-in page runs scripts without SRI")
	}
	c.submitPassword("wrong password!")
	c.waitText("That password is not correct.")
	var focused bool
	c.eval(`document.activeElement === document.querySelector('input[type=password]') && document.activeElement.getAttribute('aria-invalid') === 'true'`, &focused)
	if !focused {
		t.Error("a wrong password doesn't keep focus in the marked field")
	}
	c.submitPassword("correct horse battery")
	c.waitURL(e.siteURL(docs) + "/a/?x=1")
	c.waitText("page a")

	// The local session holds across navigations, without the sign-in page.
	c.open(e.siteURL(docs) + "/")
	c.waitURL(e.siteURL(docs) + "/")
	c.waitText("home")

	// After the session lifetime (7 days by default), the password is asked again.
	e.clock.Advance(7*24*time.Hour + time.Minute)
	c.open(e.siteURL(docs) + "/")
	c.waitText("Enter the password")
	c.submitPassword("correct horse battery")
	c.waitText("home")

	// The access mode changes while the sign-in page is open: the page starts over with the new mode.
	e.putAccess(alice, apitypes.ProjectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPassword, Password: "preview password"})
	c.open(e.siteURL("pr-3."+docs) + "/")
	c.waitText("Enter the password", "pr-3."+docs)
	e.putAccess(alice, apitypes.ProjectPreviewDefaultAccessPath("docs"), apitypes.AccessUpdate{Mode: apitypes.AccessPrivate})
	c.submitPassword("preview password")
	c.waitText("access settings changed", "Sign in to continue", "Continue with")

	// Sign-in links expire after 10 minutes.
	e.clock.Advance(11 * time.Minute)
	c.click("Continue with")
	c.waitText("This sign-in link has expired")

	// Signing out of the site from the site itself.
	c.open(e.siteURL(docs) + apitypes.SiteLogoutPath)
	c.waitText("Sign out of", docs)
	c.click("Sign out of this site")
	c.waitText("Enter the password")
	if code, _ := e.body(docs, "/"); code != http.StatusUnauthorized {
		t.Fatalf("anonymous request after logout: %d", code)
	}
}

// Private sites: forge sign-in through the OAuth round trip, single sign-on to a sibling preview,
// a custom domain, denial for an account without access and switching accounts, and logout
// everywhere.
func TestBrowserPrivate(t *testing.T) {
	e := newEnv(t, "")
	alice := e.mustLogin("alice", "")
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
	// Custom domains are served on the standard port (their URLs carry no port), so Chrome maps the
	// whole host, port included, to the test server.
	custom := "http://" + domain
	c := e.chrome(map[string]string{domain: "127.0.0.1:" + e.port})

	// A forge sign-in failure that lost its transaction shows the expired page.
	c.open(e.url + apitypes.ViewerUIPath + "?error=oauth_failed")
	c.waitText("This sign-in link has expired")

	// Production on its custom domain: sign in with the forge, back to the original page.
	c.open(custom + "/?from=test")
	c.waitText("Sign in to continue", domain, "Continue with")
	c.click("Continue with")
	c.approveAs("alice")
	c.waitURL(custom + "/?from=test")
	c.waitText("docs")

	// Single sign-on: the sibling preview continues without asking.
	c.open(e.siteURL("pr-3."+docs) + "/")
	c.waitURL(e.siteURL("pr-3."+docs) + "/")
	c.waitText("pr3")

	// Sign out everywhere ends both sites' sessions and the forge login.
	c.open(custom + apitypes.SiteLogoutPath)
	c.waitText("Sign out of", domain)
	c.click("Sign out everywhere")
	c.waitText("Sign in to continue")
	c.open(e.siteURL("pr-3."+docs) + "/")
	c.waitText("Sign in to continue")
	var signedIn bool
	c.eval(`document.body.innerText.includes('Continue as')`, &signedIn)
	if signedIn {
		t.Fatal("still signed in to the forge after signing out everywhere")
	}

	// An account without explicit access is denied without learning about the repository, and can
	// switch accounts.
	c.click("Continue with")
	c.approveAs("dave")
	c.waitText("You can't view this site", "dave")
	if strings.Contains(c.text(), "acme") {
		t.Fatalf("the denial names the repository:\n%s", c.text())
	}
	c.click("Use another account")
	c.approveAs("alice")
	c.waitURL(e.siteURL("pr-3."+docs) + "/")
	c.waitText("pr3")

	// A policy logout keeps the forge login but asks before using it again.
	c.open(e.siteURL("pr-3."+docs) + apitypes.SiteLogoutPath)
	c.click("Sign out of this site")
	c.waitText("Continue as alice", "Use another account")
	c.click("Continue as alice")
	c.waitURL(e.siteURL("pr-3."+docs) + "/")
	c.waitText("pr3")
}
