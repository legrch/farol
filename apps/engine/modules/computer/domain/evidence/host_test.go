package evidence

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// A report of a desktop that knew of no fault reads as it did before there were
// these members, and one that was told holds only what it was told.
func TestOnlyWhatWasFoundIsReported(t *testing.T) {
	if got := (Facts{}).found(); len(got) != 0 {
		t.Fatal(got)
	}
	code, exit := "UPDATE_NETWORK_FAILURE", int32(2)
	got := string(document.Compact(document.New(Facts{
		Update: &Update{Phase: "failed", Code: &code},
		Tunnel: &Tunnel{WasRunning: new(true), Unresolved: true, ExitCode: &exit},
		Ends:   []End{{At: "a", Source: "go-backend", Phase: "active", Event: "failure", Code: "c", State: "observed"}},
	}.found()...)))
	want := `{"update":{"phase":"failed","code":"UPDATE_NETWORK_FAILURE"},` +
		`"tunnel":{"current":false,"wasRunning":true,"unresolved":true,"exitCode":2},` +
		`"ends":[{"at":"a","source":"go-backend","phase":"active","event":"failure","code":"c","state":"observed","forced":false}]}`
	if got != want {
		t.Fatal(got)
	}
}
