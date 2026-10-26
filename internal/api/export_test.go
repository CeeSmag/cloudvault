package api

// SetIdempotencyHook makes fn run just before every idempotent request starts
// (tests use it to hold a request in flight).
func (s *Server) SetIdempotencyHook(fn func()) { s.idemBeforeRun = fn }
