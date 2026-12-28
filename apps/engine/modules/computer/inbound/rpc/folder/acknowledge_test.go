package folder

import (
	"reflect"
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestAcknowledgeIsBoundedByItsDeadline(t *testing.T) {
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.acknowledge", "one", bodies()["computer.folder.acknowledge"]), `{"status":"done",`+shownState+`}`)
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{service.AcknowledgeCommand{Facts: told, OperationID: "operation"}}) {
		t.Fatalf("%#v", owner.calls)
	}
}
