package admission

// Leave releases the slot taken by one successful Enter. The caller must call
// it exactly once for each successful Enter; an unmatched Leave would release
// another caller's slot or block while the slot is free.
func (s *Capability) Leave() {
	<-s.slot
}
