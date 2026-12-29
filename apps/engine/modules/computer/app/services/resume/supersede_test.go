package resume

import (
	"context"
	"testing"
)

// The owner's takeover is decided in the same step as the launch's start, so
// none slips between the last look and the start. A later run still starts.
func TestATakeoverIsDecidedWithTheLaunchStart(t *testing.T) {
	w := compose(t, ready())
	if _, err := w.service.Supersede(context.Background(), SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	if got := w.service.start(0, true); got != StartRefused {
		t.Fatal(got)
	}
	w.expect("")
	if got := w.service.start(0, false); got != Started {
		t.Fatal(got)
	}
}
