package journal

import (
	"testing"
)

func TestRetirementCopyIsDetachedAndComparisonIsExact(t *testing.T) {
	write := func() RetirementWrite {
		return RetirementWrite{Scope: Scope{ProfileID: "profile", BackendGeneration: "backend"}, Root: Root{Device: 1, Inode: 2, OwnerUID: 3}, PreviousRevision: 4, Revision: 5, Turns: []RetirementTurn{{ReleasedRevision: 5}}}
	}
	original := write()
	copied := CopyRetirement(original)
	if !SameRetirement(original, copied) {
		t.Fatal("copy differs from original")
	}
	copied.Turns[0].ReleasedRevision = 6
	if original.Turns[0].ReleasedRevision != 5 {
		t.Fatal("copy shares turn storage")
	}
	if empty := CopyRetirement(RetirementWrite{Turns: []RetirementTurn{}}); empty.Turns == nil {
		t.Fatal("copy lost the known-empty turn list")
	}
	if CopyRetirement(RetirementWrite{}).Turns != nil {
		t.Fatal("copy invented a turn list")
	}
	for name, change := range map[string]func(*RetirementWrite){
		"scope":    func(w *RetirementWrite) { w.Scope.BackendGeneration = "other" },
		"root":     func(w *RetirementWrite) { w.Root.Inode++ },
		"previous": func(w *RetirementWrite) { w.PreviousRevision++ },
		"revision": func(w *RetirementWrite) { w.Revision++ },
		"missing":  func(w *RetirementWrite) { w.Turns = nil },
		"count":    func(w *RetirementWrite) { w.Turns = append(w.Turns, RetirementTurn{}) },
		"turn":     func(w *RetirementWrite) { w.Turns[0].AcknowledgedRevision++ },
	} {
		changed := write()
		change(&changed)
		if SameRetirement(write(), changed) || SameRetirement(changed, write()) {
			t.Fatal("changed retirement compared equal:", name)
		}
	}
	empty := write()
	empty.Turns = []RetirementTurn{}
	absent := empty
	absent.Turns = nil
	if SameRetirement(empty, absent) || SameRetirement(absent, empty) {
		t.Fatal("absent and known-empty turn lists compared equal")
	}
	if SameRetirement(RetirementWrite{}, RetirementWrite{}) {
		t.Fatal("absent turn lists compared equal")
	}
}
