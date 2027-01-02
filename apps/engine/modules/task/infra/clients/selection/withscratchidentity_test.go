package selection

import "testing"

func TestWithScratchIdentityKeepsABoundFollowupWitnessBound(t *testing.T) {
	plain := AuthoritySnapshot{Selection: testSelection()}
	pinned := plain.WithScratchIdentity(7, 4)
	if pinned.Selection.ScratchDevice != 7 || pinned.Selection.ScratchInode != 4 || pinned.Followup != (FollowupQualification{}) || plain.Selection.ScratchInode != 0 {
		t.Fatal("identity was not named on the copy alone", pinned)
	}
	bound := plain
	bound.Followup = FollowupQualification{
		Selection: bound.Selection,
		Witness:   FollowupSchemaWitness{Kind: FollowupSchemaKind},
	}
	if pinned = bound.WithScratchIdentity(7, 4); pinned.Followup.Selection != pinned.Selection {
		t.Fatal("bound witness was crossed")
	}
	crossed := bound
	crossed.Followup.Selection.SocketPath = "/other/socket"
	if pinned = crossed.WithScratchIdentity(7, 4); pinned.Followup != crossed.Followup {
		t.Fatal("unbound witness was repaired")
	}
}

// A grant of stop covers the whole selection, so a route or scratch named later
// moves it too; one bound elsewhere is left for check to refuse.
func TestWithScratchIdentityMovesABoundInterruptWitness(t *testing.T) {
	granted := authoritySnapshot()
	granted.Interrupt = authorityInterrupt(granted.Selection)
	if moved := granted.WithScratchIdentity(7, 4); moved.Interrupt.Selection != moved.Selection || moved.Selection == granted.Selection || Check(moved) != nil {
		t.Fatal("bound witness was crossed")
	}
	crossed := granted
	crossed.Interrupt.Selection.SocketPath = "/other/socket"
	if moved := crossed.WithScratchIdentity(7, 4); moved.Interrupt != crossed.Interrupt {
		t.Fatal("unbound witness was repaired")
	}
	absent := granted
	absent.Interrupt = InterruptQualification{}
	if moved := absent.WithScratchIdentity(7, 4); moved.Interrupt != (InterruptQualification{}) {
		t.Fatal("absent interrupt was invented")
	}
}
