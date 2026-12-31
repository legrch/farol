package resume

import (
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The window does not say that Farol connects again while a check goes on under
// the hold.
func TestAHeldConnectionIsNotSaidToComeBack(t *testing.T) {
	w := compose(t, ready())
	w.launch(unsettled)
	w.told(connector.StopUnsaved)
	w.set(func() { w.taken["slot"] = true })
	w.write(marked)
	w.answered()
	if w.view() != connector.WaitingFolder || w.restoring() {
		t.Fatal(w.view(), w.restoring())
	}
}
