package mutation

import (
	"testing"
)

// A rejoin without a journal discloses nothing.
func TestSettingsReadsNothingWithoutAJournal(t *testing.T) {
	if out, err := settingsEngine().Reader("op", 3); out != nil || err == nil {
		t.Fatal(out, err)
	}
}
