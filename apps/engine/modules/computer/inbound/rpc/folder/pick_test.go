package folder

import (
	"reflect"
	"testing"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestPickKeepsEveryMemberOfThePick(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordUnknown, Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.pick", "one",
		`{"picked":{"answer":"chosen","root":"/root","label":"root","identity":{"device":"1","inode":"2"}}}`),
		`{"status":"unknown","code":"WORKSPACE_MUTATION_OUTCOME_UNKNOWN",`+shownState+`,"selectionId":"selection","displayPath":"/root"}`)
	owner.outcome = connector.Outcome{Status: connector.RecordDone}
	answers(t, call(t, methods, "computer.folder.pick", "two", `{"picked":{"answer":"cancelled"}}`), `{"status":"done",`+shownState+`}`)
	want := []any{
		foldercap.PickCommand{Facts: told, Picked: rules.Picked{Answer: rules.PickChosen, Root: "/root", Label: "root",
			Identity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		foldercap.PickCommand{Facts: told, Picked: rules.Picked{Answer: "cancelled"}},
	}
	if !reflect.DeepEqual(owner.calls, want) {
		t.Fatalf("%#v", owner.calls)
	}
}
