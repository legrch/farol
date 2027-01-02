package mutation

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A rejoin without a journal discloses nothing.
func TestSettingsReadsNothingWithoutAJournal(t *testing.T) {
	if out, err := settingsEngine().Reader(capabilityport.ReaderParams{
		Operation:  "op",
		Generation: 3,
	}); out != nil || err == nil {
		t.Fatal(out, err)
	}
}
