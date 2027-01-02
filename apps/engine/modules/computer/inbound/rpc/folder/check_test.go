package folder

import (
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestCheckNamesItsFolderAndCheck(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.check", "one", `{"workspaceId":"w","checkId":"c"}`), `{"status":"done",`+shownState+`}`)
	owner.outcome = connector.Outcome{
		Status: connector.RecordUnknown,
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
	}
	answers(t, call(t, methods, "computer.folder.check", "two", `{"workspaceId":"w","checkId":"c"}`), `{"status":"unknown","code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN",`+shownState+`}`)
	want := capabilityport.FolderCheckCommand{
		WorkspaceID: "w",
		CheckID:     "c",
	}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
