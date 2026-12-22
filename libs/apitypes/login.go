package apitypes

import "github.com/forge-pages/forge-pages/libs/wire"

// Login modes: LoginStartRequest.Mode (empty: the server picks) and LoginStart.Mode.
const (
	LoginModeAuto    = ""
	LoginModeDevice  = "device"
	LoginModeBrowser = "browser"
)

// Login states: LoginPoll.Status.
const (
	LoginPending = "pending"
	// LoginConfirmationRequired asks for the code the browser login showed, sent back as
	// LoginPollRequest.ConfirmationCode.
	LoginConfirmationRequired = "confirmation_required"
	LoginDone                 = "done"
)

// LoginStartRequest starts a login (POST LoginStartPath). Sent with a session token, the new
// identity is linked to that session's account instead.
type LoginStartRequest = wire.LoginStartRequest

// LoginStart tells the client how to continue a login.
type LoginStart = wire.LoginStart

// LoginPollRequest asks for a login's state (POST LoginPollPath).
type LoginPollRequest = wire.LoginPollRequest

// LoginPoll is a login's state. Once done, it carries either a new session (SessionToken) or,
// when an identity was linked to the account that's logged in, Linked: that session stays in use.
// Fields are in JSON key order, like the maps the server encodes today.
type LoginPoll = wire.LoginPoll
