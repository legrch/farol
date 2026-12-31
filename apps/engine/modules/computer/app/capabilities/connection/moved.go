package connection

// Moved ends the waits: a file mark moved. It never blocks and asks nothing.
func (s *Capability) Moved() {
	s.move()
}
