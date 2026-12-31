package resume

import (
	"testing"
)

// The owner's takeover is decided in the same step as the launch's start, so
// none slips between the last look and the start. A later run still starts.
func TestATakeoverIsDecidedWithTheLaunchStart(t *testing.T) {
	w := compose(t, ready())
	w.service.Supersede()
	if got := w.service.start(0, true); got != startRefused {
		t.Fatal(got)
	}
	w.expect("")
	if got := w.service.start(0, false); got != started {
		t.Fatal(got)
	}
}
