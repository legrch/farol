package publication

// HoldPublication serializes connector IO with publication, admission,
// renewal, retirement and continuity IO.
func (s Session[A]) HoldPublication(run func() error) error {
	if run == nil {
		return s.Publications.unavailable()
	}
	gate := s.Publications.effects
	gate.Lock()
	defer gate.Unlock()
	return run()
}
