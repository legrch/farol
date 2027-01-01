package folder

import (
	"reflect"
	"strings"
	"testing"

	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestApplyMakesTheEditUnderItsDeadline(t *testing.T) {
	written := &folder.Mutation{OperationID: "operation", WorkspaceID: "workspace", ResultRetention: "durable", Redelivered: true,
		Receipt: mutation.Receipt{RelativePath: "a.txt", Operation: "edit", Bytes: 7, Replacements: 1, AfterSHA256: strings.Repeat("a", 64)}}
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, mutation: written, offered: "operation"}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.apply", "one", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+
		`,"mutation":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","operation":"edit","bytes":"7","replacements":1,`+
		`"afterSHA256":"`+written.AfterSHA256+`","resultRetention":"durable","redelivered":true},"offered":"operation"}`)
	owner.mutation = nil
	owner.offered = ""
	answers(t, call(t, methods, "computer.folder.apply", "two", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+`}`)
	want := foldersvc.ApplyCommand{OperationID: "operation", OldText: "a", NewText: "b"}
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
