package settings

import (
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// A change that waits for its turn has stated nothing yet: the one that holds the
// turn publishes with its own measurement.
func TestAMeasurementIsTakenInItsChangesTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		enable(t, s)
		over := make(chan struct{})
		w.on = map[string]func(){"saved": func() {
			go func() {
				defer close(over)
				outcome(t, recordHost(t, s, measuredOf(otherDigest, true)), Done, "")
			}()
			synctest.Wait()
			if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
				t.Errorf("held in the turn of the first: %+v", got)
			}
		}}
		outcome(t, recordHost(t, s, measuredOf(chosenDigest, true)), Done, "")
		<-over
		if got := provenOf(t, s); got.ExecutableSHA256 != otherDigest {
			t.Fatalf("held after the second: %+v", got)
		}
	})
}

// A measurement counts only with its written change, and a
// change that is not written leaves what was proven before it.
func TestAMeasurementCountsOnlyWithItsWrittenRecord(t *testing.T) {
	for name, row := range map[string]struct {
		fail   func(*world)
		counts bool
	}{
		"written": {func(*world) {}, true},
		"refused": {func(w *world) { w.save = errPort }, false},
		"unknown": {func(w *world) { w.publish = errPort }, false},
	} {
		s, w := open(t, verified(t))
		enable(t, s)
		before := &settings.Controls{ExecutableSHA256: otherDigest}
		s.measured.held, s.measured.served = before, before
		seen := false
		row.fail(w)
		w.on = map[string]func(){"withdraw": func() { seen = provenOf(t, s).ExecutableSHA256 == chosenDigest }}
		recordHost(t, s, measuredOf(chosenDigest, true))
		if got := provenOf(t, s); !seen || (got != before) != row.counts {
			t.Errorf("%s: stated %t, held %+v", name, seen, got)
		}
	}
}
