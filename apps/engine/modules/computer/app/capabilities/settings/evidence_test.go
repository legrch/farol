package settings_test

import "testing"

func TestEvidenceIsTheOwnersDocument(t *testing.T) {
	owner := owned(&memory{})
	// Before the owner read the file it says why it shows none.
	if got, code, err := owner.Shown(t.Context()); got != nil || code != "SETTINGS_READ_FAILED" || err != nil {
		t.Fatal(got, code, err)
	}
	owner.Initialize(t.Context(), false)
	if got, code, err := owner.Shown(t.Context()); got == nil || code != "" || err != nil {
		t.Fatal(got, code, err)
	}
}
