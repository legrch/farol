package settings_test

import (
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
)

func TestEvidenceIsTheOwnersDocument(t *testing.T) {
	owner := owned(&memory{})
	report := app.Evidence{Settings: owner}
	// Before the owner read the file it says why it shows none.
	if got, code, err := report.Shown(t.Context()); got != nil || code != "SETTINGS_READ_FAILED" || err != nil {
		t.Fatal(got, code, err)
	}
	owner.Initialize(t.Context(), false)
	if got, code, err := report.Shown(t.Context()); got == nil || code != "" || err != nil {
		t.Fatal(got, code, err)
	}
}
