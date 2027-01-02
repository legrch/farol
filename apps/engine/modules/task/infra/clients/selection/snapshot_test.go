package selection

import "testing"

func TestReboundChangesOnlyMatchingWitnesses(t *testing.T) {
	original := authoritySnapshot()
	original.Interrupt = authorityInterrupt(original.Selection)
	original.Followup.Selection.SocketPath = "/different"
	updated := original.rebound(func(s *Selection) { s.SocketPath = "/new" })
	if updated.Selection.SocketPath != "/new" || updated.Interrupt.Selection != updated.Selection || updated.Followup != original.Followup {
		t.Fatal("wrong selection on rebound")
	}
}
