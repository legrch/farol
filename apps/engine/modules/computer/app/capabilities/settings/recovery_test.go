package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The record of an edit is no change of the owner: over a writer that serves
// nothing any more it is not held as one.
func TestTheRecordOfAnEditIsNotHeldAsAChangeOfTheOwner(t *testing.T) {
	for name, fail := range map[string]func(*Capability, *world){
		"withdrawal":  func(_ *Capability, w *world) { w.withdraw = errPort },
		"publication": func(_ *Capability, w *world) { w.publish = errPort },
		"lost writer": func(s *Capability, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		expected := slotFor(t, s)
		fail(s, w)
		got := replace(t, s, Replacing{
			Expected:   expected,
			Next:       pending(),
			Invalidate: true,
		})
		shown := s.Snapshot(t.Context())
		if got.Written == document.Committed || shown.Withheld || w.served {
			t.Error(name, got.Written, shown.Withheld, w.served)
		}
	}
}
