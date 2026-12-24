package container

// underLedgerGate changes self-test state with the ledger lock held, as its
// owners do.
func underLedgerGate(s *SettingsMutationIngress, change func()) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	change()
}
