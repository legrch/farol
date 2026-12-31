package connection

// Supersede keeps the launch's own resume from starting anything.
func (s *Capability) Supersede() {
	s.deps.Resume.Supersede()
}
