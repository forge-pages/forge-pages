package fakeforge

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type apiCtx struct {
	login string // "" when anonymous
	bot   bool   // token unknown to the forge, treated as a CI job token
}

type apiHandler func(w http.ResponseWriter, r *http.Request, c apiCtx)

// api resolves the bearer token. Unknown tokens are accepted as a CI job token ("github-actions[bot]")
// but carry no user permissions.
func (s *Server) api(h apiHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var c apiCtx
		auth := r.Header.Get("Authorization")
		tok := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token "))
		if auth != "" && tok != "" {
			s.mu.Lock()
			login, ok := s.tokens[tok]
			s.mu.Unlock()
			if ok {
				c.login = login
			} else {
				c.bot = true
			}
		}
		h(w, r, c)
	}
}

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}

func (s *Server) apiUser(w http.ResponseWriter, _ *http.Request, c apiCtx) {
	if c.login == "" {
		apiError(w, http.StatusUnauthorized, "Requires authentication")
		return
	}
	s.mu.Lock()
	u, _ := s.user(c.login)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login, "type": "User"})
}

func (s *Server) apiUsers(w http.ResponseWriter, r *http.Request, _ apiCtx) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := r.PathValue("name")
	if o, ok := s.org(name); ok {
		writeJSON(w, http.StatusOK, map[string]any{"id": o.ID, "login": o.Login, "type": "Organization"})
		return
	}
	if u, ok := s.user(name); ok {
		writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login, "type": "User"})
		return
	}
	apiError(w, http.StatusNotFound, "Not Found")
}

func (s *Server) apiOrg(w http.ResponseWriter, r *http.Request, _ apiCtx) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o, ok := s.org(r.PathValue("org")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"id": o.ID, "login": o.Login, "type": "Organization"})
		return
	}
	apiError(w, http.StatusNotFound, "Not Found")
}

func (s *Server) apiMembership(w http.ResponseWriter, r *http.Request, c apiCtx) {
	if c.login == "" {
		apiError(w, http.StatusUnauthorized, "Requires authentication")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.org(r.PathValue("org"))
	if !ok {
		apiError(w, http.StatusNotFound, "Not Found")
		return
	}
	role := ""
	for _, m := range o.Members {
		if strings.EqualFold(m, c.login) {
			role = "member"
		}
	}
	for _, m := range o.Owners {
		if strings.EqualFold(m, c.login) {
			role = "admin"
		}
	}
	if role == "" {
		apiError(w, http.StatusNotFound, "Not Found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state": "active", "role": role,
		"organization": map[string]any{"id": o.ID, "login": o.Login},
	})
}

func (s *Server) repoJSON(r Repo, login string) map[string]any {
	perm := s.permission(r, login)
	ownerID, _ := s.ownerID(r.Owner)
	ownerType := "User"
	if _, ok := s.org(r.Owner); ok {
		ownerType = "Organization"
	}
	return map[string]any{
		"id":        r.ID,
		"name":      r.Name,
		"full_name": r.Owner + "/" + r.Name,
		"private":   r.Private,
		"owner":     map[string]any{"id": ownerID, "login": r.Owner, "type": ownerType},
		"permissions": map[string]bool{
			"admin": perm == "admin",
			"push":  perm == "admin" || perm == "write",
			"pull":  perm != "none",
		},
	}
}

func (s *Server) apiRepo(w http.ResponseWriter, r *http.Request, c apiCtx) {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo, ok := s.repo(r.PathValue("owner"), r.PathValue("repo"))
	if !ok || s.permission(repo, c.login) == "none" {
		apiError(w, http.StatusNotFound, "Not Found")
		return
	}
	writeJSON(w, http.StatusOK, s.repoJSON(repo, c.login))
}

func (s *Server) apiRepoByID(w http.ResponseWriter, r *http.Request, c apiCtx) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, repo := range s.state.Repos {
		if repo.ID == id && s.permission(repo, c.login) != "none" {
			writeJSON(w, http.StatusOK, s.repoJSON(repo, c.login))
			return
		}
	}
	apiError(w, http.StatusNotFound, "Not Found")
}

func (s *Server) commentAuthor(c apiCtx) User {
	if c.login != "" {
		u, _ := s.user(c.login)
		return u
	}
	return User{ID: 41898282, Login: "github-actions[bot]"}
}

func (s *Server) apiListComments(w http.ResponseWriter, r *http.Request, _ apiCtx) {
	n, _ := strconv.Atoi(r.PathValue("n"))
	out := s.Comments(r.PathValue("owner")+"/"+r.PathValue("repo"), n)
	if out == nil {
		out = []Comment{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiCreateComment(w http.ResponseWriter, r *http.Request, c apiCtx) {
	if c.login == "" && !c.bot {
		apiError(w, http.StatusUnauthorized, "Requires authentication")
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	n, _ := strconv.Atoi(r.PathValue("n"))
	s.mu.Lock()
	cm := &Comment{
		ID: s.nextComment, Repo: r.PathValue("owner") + "/" + r.PathValue("repo"), Number: n,
		Body: body.Body, User: s.commentAuthor(c), CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	s.nextComment++
	s.comments = append(s.comments, cm)
	out := *cm
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) apiUpdateComment(w http.ResponseWriter, r *http.Request, c apiCtx) {
	if c.login == "" && !c.bot {
		apiError(w, http.StatusUnauthorized, "Requires authentication")
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cm := range s.comments {
		if cm.ID == id {
			cm.Body = body.Body
			cm.UpdatedAt = time.Now().UTC()
			writeJSON(w, http.StatusOK, cm)
			return
		}
	}
	apiError(w, http.StatusNotFound, "Not Found")
}

// GET /comments — every stored comment, newest first.
func (s *Server) handleComments(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	var b strings.Builder
	if len(s.comments) == 0 {
		b.WriteString("<p><em>No comments yet.</em></p>")
	}
	for i := len(s.comments) - 1; i >= 0; i-- {
		c := s.comments[i]
		fmt.Fprintf(&b, "<h3>%s #%d — comment %d by %s</h3><pre>%s</pre><hr>",
			template.HTMLEscapeString(c.Repo), c.Number, c.ID, template.HTMLEscapeString(c.User.Login), template.HTMLEscapeString(c.Body))
	}
	s.mu.Unlock()
	render(w, template.HTML(b.String()))
}
