package apitypes

import "time"

// The viewer sign-in endpoints live on the public_url host, beside the viewer UI (spec 11.4). They
// use a host-only cookie, never a management session.
const (
	// ViewerUIPath is the viewer UI's login page; it takes ?tx=<transaction> (and ?error=<code>).
	ViewerUIPath = "/auth/viewer/"
	// ViewerLogoutUIPath is the viewer UI's logout page; it takes ?ticket=<ticket>.
	ViewerLogoutUIPath = "/auth/viewer/logout"
	// ViewerAPIPrefix is where the JSON endpoints below are.
	ViewerAPIPrefix = "/auth/viewer/api"
	// ViewerSessionPath: GET ViewerSession.
	ViewerSessionPath = ViewerAPIPrefix + "/session"
	// ViewerLogoutPath: POST ViewerLogoutRequest → ViewerRedirect.
	ViewerLogoutPath = ViewerAPIPrefix + "/logout"
	// ViewerCSRFHeader carries ViewerSession.CSRFToken on every POST.
	ViewerCSRFHeader = "X-Forge-Pages-CSRF"
)

// Reserved paths on site hosts, handled by the server before the site.
const (
	SiteAuthPath   = "/.forge-pages/auth"   // ?code=<one-time code>
	SiteLogoutPath = "/.forge-pages/logout" // starts a logout
)

// Viewer logout scopes (ViewerLogoutRequest.Scope).
const (
	ViewerLogoutPolicy = "policy" // this site's policy, on all its hosts
	ViewerLogoutAll    = "all"    // every viewer session of this browser
)

// ViewerTransactionPath is one sign-in transaction. GET: ViewerTransaction.
func ViewerTransactionPath(tx string) string { return ViewerAPIPrefix + "/transactions/" + tx }

// ViewerCompletePath finishes a transaction with an existing grant. POST {}: ViewerRedirect.
func ViewerCompletePath(tx string) string { return ViewerTransactionPath(tx) + "/complete" }

// ViewerPasswordPath submits a password. POST ViewerPasswordRequest: ViewerRedirect.
func ViewerPasswordPath(tx string) string { return ViewerTransactionPath(tx) + "/password" }

// ViewerOAuthPath starts the forge sign-in. POST ViewerOAuthStartRequest: ViewerOAuthStart.
func ViewerOAuthPath(tx string) string { return ViewerTransactionPath(tx) + "/oauth" }

// ViewerLogoutTicketPath describes a logout ticket. GET: ViewerLogoutInfo.
func ViewerLogoutTicketPath(ticket string) string { return ViewerLogoutPath + "/" + ticket }

// ViewerIdentity is a forge account the browser is signed in with.
type ViewerIdentity struct {
	Forge     string `json:"forge"`
	ForgeType string `json:"forge_type"`
	Username  string `json:"username"`
}

// ViewerSession is the browser's central viewer state.
type ViewerSession struct {
	CSRFToken  string           `json:"csrf_token"`
	Identities []ViewerIdentity `json:"identities"`
}

// ViewerForge is the forge a private site signs in with.
type ViewerForge struct {
	Host string `json:"host"`
	Type string `json:"type"`
	Name string `json:"name"` // display name, e.g. "GitHub"
}

// ViewerTransaction describes a pending sign-in. It never names the repository or its owner.
type ViewerTransaction struct {
	Host           string          `json:"host"`
	Mode           string          `json:"mode"` // AccessPassword, AccessPrivate, or AccessPublic (complete redirects)
	Forge          *ViewerForge    `json:"forge,omitempty"`
	LoginAvailable bool            `json:"login_available"`
	SignedInAs     *ViewerIdentity `json:"signed_in_as,omitempty"`
	// PasswordGranted is set when the browser already holds a grant for this exact policy.
	PasswordGranted bool `json:"password_granted"`
	// AutoContinue asks the UI to call complete right away.
	AutoContinue bool      `json:"auto_continue"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ViewerPasswordRequest submits a policy's password.
type ViewerPasswordRequest struct {
	Password string `json:"password"`
}

// ViewerOAuthStartRequest starts the forge sign-in. SwitchAccount forgets the browser's current
// login on that forge first.
type ViewerOAuthStartRequest struct {
	SwitchAccount bool `json:"switch_account,omitempty"`
}

// ViewerOAuthStart is where the browser goes next.
type ViewerOAuthStart struct {
	AuthorizeURL string `json:"authorize_url"`
}

// ViewerRedirect is where the browser goes next. RedirectURL may be empty after a logout.
type ViewerRedirect struct {
	RedirectURL string `json:"redirect_url"`
}

// ViewerLogoutInfo describes a logout ticket.
type ViewerLogoutInfo struct {
	Host      string `json:"host"`
	Mode      string `json:"mode"`
	ReturnURL string `json:"return_url"`
}

// ViewerLogoutRequest ends viewer sessions. Ticket is required for ViewerLogoutPolicy.
type ViewerLogoutRequest struct {
	Ticket string `json:"ticket,omitempty"`
	Scope  string `json:"scope"`
}
