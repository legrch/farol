package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Any other write leaves the access that is served alone while a measurement is
// behind: it is told to the publication in force, and a failure of that is no
// failure of the write.
func TestAnUnrelatedWriteWithdrawsNothingForAMeasurement(t *testing.T) {
	for name, failure := range map[string]error{"told": nil, "not told": errPort} {
		s, w := open(t, verified(t))
		behind(s, "a")
		w.withdraw, w.amend = errPort, failure
		outcome(t, change(t, s, ChangeCommand{Beside: func() func() { return nil }, Edit: func(d *document.Object) (*document.Object, error) {
			return d.With("general.openAtLaunch", "computer"), nil
		}}), Done, "")
		if order := w.order(); order != "save amend" || s.doubted != nil || s.lost() || w.published.Text("general.openAtLaunch") != "computer" {
			t.Fatal(name, order)
		}
		// So does the record of an edit under way.
		behind(s, "b")
		if got := replace(t, s, ReplaceCommand{Expected: slot(t, s), Next: pending()}); got.Publication != rules.DocumentCommitted {
			t.Fatal(name, got.Publication)
		}
		if order := w.order(); order != "lease save amend" {
			t.Fatal(name, "an edit", order)
		}
	}
}
