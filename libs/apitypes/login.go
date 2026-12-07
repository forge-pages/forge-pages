package apitypes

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
type LoginStartRequest struct {
	Forge  string `json:"forge"`  // empty: the server's only login forge
	Invite string `json:"invite"` // needed for the first login of a new account
	Mode   string `json:"mode"`   // LoginModeAuto, LoginModeDevice or LoginModeBrowser
}

// LoginStart tells the client how to continue a login.
type LoginStart struct {
	RequestID               string `json:"request_id"`
	Mode                    string `json:"mode"` // LoginModeDevice | LoginModeBrowser
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	UserCode                string `json:"user_code,omitempty"`
	BrowserURL              string `json:"browser_url,omitempty"`
	Interval                int    `json:"interval"`   // seconds between polls
	ExpiresIn               int    `json:"expires_in"` // seconds
}

// LoginPollRequest asks for a login's state (POST LoginPollPath).
type LoginPollRequest struct {
	RequestID        string `json:"request_id"`
	ConfirmationCode string `json:"confirmation_code,omitempty"`
}

// LoginPoll is a login's state. Once done, it carries either a new session (SessionToken) or,
// when an identity was linked to the account that's logged in, Linked: that session stays in use.
// Fields are in JSON key order, like the maps the server encodes today.
type LoginPoll struct {
	Account      *Account `json:"account,omitempty"`
	Linked       bool     `json:"linked,omitempty"`
	SessionToken string   `json:"session_token,omitempty"`
	Status       string   `json:"status"` // LoginPending | LoginConfirmationRequired | LoginDone
}
