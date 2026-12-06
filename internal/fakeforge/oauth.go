package fakeforge

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var page = template.Must(template.New("page").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>fakeforge</title>
<style>body{font:15px system-ui;max-width:40rem;margin:3rem auto;padding:0 1rem}button{font:inherit;margin:.2rem;padding:.4rem .8rem}code{background:#eee;padding:.1rem .3rem}</style>
</head><body><h1>fakeforge</h1>{{.}}</body></html>`))

func render(w http.ResponseWriter, body template.HTML) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, body)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	render(w, template.HTML(`<p>Fake forge for forge-pages development.</p><ul>
<li><a href="/.well-known/openid-configuration">OIDC discovery</a></li>
<li><a href="/mint?repo=acme/docs">/mint?repo=acme/docs&amp;ref=refs/heads/main&amp;aud=…&amp;shape=github|gitlab|forgejo</a></li>
<li><a href="/login/device">Device login approvals</a></li>
<li><a href="/comments">PR comments</a></li></ul>`))
}

// GET /login/oauth/authorize — shows a user picker (or auto-approves).
func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := &pendingAuth{
		clientID: q.Get("client_id"), redirectURI: q.Get("redirect_uri"), state: q.Get("state"),
		challenge: q.Get("code_challenge"), method: q.Get("code_challenge_method"),
	}
	if p.redirectURI == "" {
		http.Error(w, "redirect_uri is required", http.StatusBadRequest)
		return
	}
	id := randHex(8)
	s.mu.Lock()
	s.pending[id] = p
	users := append([]User(nil), s.state.Users...)
	s.mu.Unlock()
	if s.AutoApprove != "" {
		http.Redirect(w, r, "/login/oauth/approve?req="+id+"&user="+url.QueryEscape(s.AutoApprove), http.StatusFound)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<p>Application <code>%s</code> wants to sign you in. Continue as:</p>", template.HTMLEscapeString(p.clientID))
	for _, u := range users {
		fmt.Fprintf(&b, `<a href="/login/oauth/approve?req=%s&user=%s"><button>%s</button></a>`, id, url.QueryEscape(u.Login), template.HTMLEscapeString(u.Login))
	}
	render(w, template.HTML(b.String()))
}

// GET /login/oauth/approve?req=…&user=… — issues a code and redirects back.
func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p, ok := s.pending[r.URL.Query().Get("req")]
	delete(s.pending, r.URL.Query().Get("req"))
	_, userOK := s.user(r.URL.Query().Get("user"))
	code := randHex(16)
	if ok && userOK {
		s.codes[code] = &authCode{
			user: r.URL.Query().Get("user"), challenge: p.challenge, challengeMeth: p.method,
			redirectURI: p.redirectURI, clientID: p.clientID, expiresAt: time.Now().Add(5 * time.Minute),
		}
	}
	s.mu.Unlock()
	if !ok || !userOK {
		http.Error(w, "unknown request or user", http.StatusBadRequest)
		return
	}
	u, err := url.Parse(p.redirectURI)
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	v := u.Query()
	v.Set("code", code)
	v.Set("state", p.state)
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// POST /login/device/code
func (s *Server) handleDeviceCode(w http.ResponseWriter, _ *http.Request) {
	dc := randHex(16)
	uc := strings.ToUpper(randHex(2) + "-" + randHex(2))
	s.mu.Lock()
	s.devices[dc] = &deviceCode{userCode: uc, expiresAt: time.Now().Add(15 * time.Minute)}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code":               dc,
		"user_code":                 uc,
		"verification_uri":          s.Issuer + "/login/device",
		"verification_uri_complete": s.Issuer + "/login/device?user_code=" + uc,
		"expires_in":                900,
		"interval":                  s.DeviceInterval,
	})
}

// GET /login/device — lists pending device codes with approve buttons.
func (s *Server) handleDevicePage(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var b strings.Builder
	only := r.URL.Query().Get("user_code")
	b.WriteString("<p>Pending device logins:</p>")
	n := 0
	for _, k := range sortedLogins(s.devices) {
		d := s.devices[k]
		if d.user != "" || d.denied || time.Now().After(d.expiresAt) || (only != "" && d.userCode != only) {
			continue
		}
		n++
		fmt.Fprintf(&b, `<form method="post"><p>Code <code>%s</code> — approve as `, d.userCode)
		fmt.Fprintf(&b, `<input type="hidden" name="user_code" value="%s">`, d.userCode)
		for _, u := range s.state.Users {
			fmt.Fprintf(&b, `<button name="user" value="%s">%s</button>`, template.HTMLEscapeString(u.Login), template.HTMLEscapeString(u.Login))
		}
		b.WriteString("</p></form>")
	}
	s.mu.Unlock()
	if n == 0 {
		b.WriteString("<p><em>none</em></p>")
	}
	render(w, template.HTML(b.String()))
}

// POST /login/device (user_code, user)
func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	if err := s.ApproveDevice(r.FormValue("user_code"), r.FormValue("user")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	render(w, template.HTML("<p>Approved. You can close this tab.</p>"))
}

// POST /login/oauth/access_token
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, "invalid_request", err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var login string
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		c, ok := s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		if !ok || time.Now().After(c.expiresAt) {
			oauthError(w, "invalid_grant", "unknown or expired code")
			return
		}
		if c.challenge != "" {
			if c.challengeMeth != "S256" || s256(r.PostForm.Get("code_verifier")) != c.challenge {
				oauthError(w, "invalid_grant", "PKCE verification failed")
				return
			}
		}
		if ru := r.PostForm.Get("redirect_uri"); ru != "" && ru != c.redirectURI {
			oauthError(w, "invalid_grant", "redirect_uri mismatch")
			return
		}
		login = c.user
	case "urn:ietf:params:oauth:grant-type:device_code":
		d, ok := s.devices[r.PostForm.Get("device_code")]
		switch {
		case !ok || time.Now().After(d.expiresAt):
			oauthError(w, "expired_token", "device code expired")
			return
		case d.denied:
			oauthError(w, "access_denied", "denied")
			return
		case d.user == "":
			oauthError(w, "authorization_pending", "waiting for the user")
			return
		}
		delete(s.devices, r.PostForm.Get("device_code"))
		login = d.user
	case "refresh_token":
		u, ok := s.refresh[r.PostForm.Get("refresh_token")]
		delete(s.refresh, r.PostForm.Get("refresh_token"))
		if !ok {
			oauthError(w, "invalid_grant", "unknown refresh token")
			return
		}
		login = u
	default:
		oauthError(w, "unsupported_grant_type", r.PostForm.Get("grant_type"))
		return
	}
	at, rt := "ffa_"+login+"_"+randHex(8), "ffr_"+randHex(16)
	s.tokens[at] = login
	s.refresh[rt] = login
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": at, "token_type": "bearer", "refresh_token": rt, "expires_in": 3600, "scope": "read:org",
	})
}

func oauthError(w http.ResponseWriter, code, desc string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": desc})
}
