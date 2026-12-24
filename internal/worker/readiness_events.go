package worker

// Readiness has its own cursor. Waking a listener never appends to the
// durable conversation journal or changes the event replay sequence.
func (s *Server) readinessVersion() uint64 {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	return s.readinessRevision
}

func (s *Server) readinessWatch(after uint64) (<-chan struct{}, bool) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if s.readinessRevision != after {
		return nil, true
	}
	if s.readinessWake == nil {
		s.readinessWake = make(chan struct{})
	}
	return s.readinessWake, false
}

// Caller holds runtimeMu and has published the new profile state.
func (s *Server) readinessChangedLocked() {
	s.readinessRevision++
	if s.readinessWake != nil {
		close(s.readinessWake)
		s.readinessWake = nil
	}
}
