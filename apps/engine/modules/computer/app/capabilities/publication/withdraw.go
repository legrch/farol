package publication

// Withdraw withdraws the fence without a claim, for shutdown. An exhausted
// fence refuses and stays withdrawn.
func (s *Capability) Withdraw() (uint64, error) {
	return s.withdraw()
}
