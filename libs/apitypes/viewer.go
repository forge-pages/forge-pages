package apitypes

import "github.com/forge-pages/forge-pages/libs/wire"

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
type ViewerIdentity = wire.ViewerIdentity

// ViewerSession is the browser's central viewer state.
type ViewerSession = wire.ViewerSession

// ViewerForge is the forge a private site signs in with.
type ViewerForge = wire.ViewerForge

// ViewerTransaction describes a pending sign-in. It never names the repository or its owner.
type ViewerTransaction = wire.ViewerTransaction

// ViewerPasswordRequest submits a policy's password.
type ViewerPasswordRequest = wire.ViewerPasswordRequest

// ViewerOAuthStartRequest starts the forge sign-in. SwitchAccount forgets the browser's current
// login on that forge first.
type ViewerOAuthStartRequest = wire.ViewerOAuthStartRequest

// ViewerOAuthStart is where the browser goes next.
type ViewerOAuthStart = wire.ViewerOAuthStart

// ViewerRedirect is where the browser goes next. RedirectURL may be empty after a logout.
type ViewerRedirect = wire.ViewerRedirect

// ViewerLogoutInfo describes a logout ticket.
type ViewerLogoutInfo = wire.ViewerLogoutInfo

// ViewerLogoutRequest ends viewer sessions. Ticket is required for ViewerLogoutPolicy.
type ViewerLogoutRequest = wire.ViewerLogoutRequest
