package settings

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The record of an edit is no change of the owner: over a writer that serves
// nothing any more it is not held as one.
func TestTheRecordOfAnEditIsNotHeldAsAChangeOfTheOwner(t *testing.T) {
	for name, fail := range map[string]func(*Service, *world){
		"withdrawal":  func(_ *Service, w *world) { w.withdraw = errPort },
		"publication": func(_ *Service, w *world) { w.publish = errPort },
		"lost writer": func(s *Service, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		expected := slot(t, s)
		fail(s, w)
		got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true})
		shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
		if err != nil || got.Publication == rules.DocumentCommitted || shown.Withheld || w.served {
			t.Error(name, got.Publication, shown.Withheld, w.served, err)
		}
	}
}
