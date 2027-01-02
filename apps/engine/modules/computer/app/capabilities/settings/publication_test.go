package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Any other write leaves the access that is served alone while a measurement is
// behind: it is told to the publication in force, and a failure of that is no
// failure of the write.
func TestAnUnrelatedWriteWithdrawsNothingForAMeasurement(t *testing.T) {
	for name, failure := range map[string]error{
		"told":     nil,
		"not told": errPort,
	} {
		s, w := open(t, verified(t))
		behind(s, "a")
		w.withdraw, w.amend = errPort, failure
		command := requested("general", string(launch("computer").Input))
		outcome(t, change(t, s, command, stated{beside: func() func() { return nil }}), Done, "")
		if order := w.order(); order != "save amend" || s.doubted != nil || s.lost() || w.published.Text("general.openAtLaunch") != "computer" {
			t.Fatal(name, order)
		}
		// So does the record of an edit under way.
		behind(s, "b")
		if got := replace(t, s, Replacing{
			Expected: slotFor(t, s),
			Next:     pending(),
		}); got.Written != document.Committed {
			t.Fatal(name, got.Written)
		}
		if order := w.order(); order != "lease save amend" {
			t.Fatal(name, "an edit", order)
		}
	}
}
