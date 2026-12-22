package server

import "context"

// GC runs one garbage collection now.
func (s *Server) GC(ctx context.Context) { s.gc(ctx) }
