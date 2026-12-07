package fakeforge

import "net/http"

// GET /comments — every stored comment, newest first.
func (s *Server) handleComments(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := make([]Comment, 0, len(s.comments))
	for i := len(s.comments) - 1; i >= 0; i-- {
		out = append(out, *s.comments[i])
	}
	s.mu.Unlock()
	render(w, "comments.html", out)
}
