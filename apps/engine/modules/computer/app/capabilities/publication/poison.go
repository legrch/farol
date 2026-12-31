package publication

// Poison withdraws the fence before any separate storage or Chat cleanup,
// then marks the root unknown. Unknown never permits a replay, a
// replacement route or a fresh journal in another root.
func (s *Capability) Poison() {
	s.poison()
}
