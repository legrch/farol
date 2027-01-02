package publication

// Changed closes when the receipt can change. Subscribe before reading it
// so a withdrawal during a Store read also wakes the follower.
func (s *Capability) Changed() <-chan struct{} {
	s.fence.Lock()
	defer s.fence.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

// The fence serializes subscriptions with withdrawal and installation.
func (s *Capability) notify() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}
