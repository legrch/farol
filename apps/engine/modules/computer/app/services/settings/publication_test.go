package settings

import (
	"testing"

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
		command := requested("general", string(launch("computer").Input))
		command.Beside = func() func() { return nil }
		outcome(t, change(t, s, command), Done, "")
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
