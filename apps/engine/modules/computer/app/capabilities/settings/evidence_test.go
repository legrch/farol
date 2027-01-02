package settings_test

import "testing"

func TestEvidenceIsTheOwnersDocument(t *testing.T) {
	owner := owned(&memory{})
	// Before the owner read the file it says why it shows none.
	if shown, err := owner.Shown(t.Context()); shown.Document != nil || shown.Code != "SETTINGS_READ_FAILED" || err != nil {
		t.Fatal(shown.Document, shown.Code, err)
	}
	owner.Initialize(t.Context(), false)
	if shown, err := owner.Shown(t.Context()); shown.Document == nil || shown.Code != "" || err != nil {
		t.Fatal(shown.Document, shown.Code, err)
	}
}
