package folder

import (
	"reflect"
	"testing"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestDiscardPassesWhatTheDesktopPushed(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.discard", "one", `{}`), `{"status":"done",`+shownState+`}`)
	owner.outcome = connector.Outcome{Status: connector.RecordUnknown, Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}
	answers(t, call(t, methods, "computer.folder.discard", "two", `{}`), `{"status":"unknown","code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN",`+shownState+`}`)
	want := foldercap.DiscardCommand{Facts: told}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
