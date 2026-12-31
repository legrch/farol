package folder

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestCancelNamesItsEdit(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.cancel", "one", `{"operationId":"operation"}`), `{"status":"done",`+shownState+`}`)
	owner.outcome = connector.Outcome{Status: connector.RecordUnknown, Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}
	answers(t, call(t, methods, "computer.folder.cancel", "two", `{"operationId":"operation"}`), `{"status":"unknown","code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN",`+shownState+`}`)
	want := service.CancelCommand{OperationID: "operation"}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
