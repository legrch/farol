package folder

import (
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestApplyMakesTheEditUnderItsDeadline(t *testing.T) {
	mutation := &service.Mutation{OperationID: "operation", WorkspaceID: "workspace", ResultRetention: "durable", Redelivered: true,
		FolderWritten: capability.FolderWritten{RelativePath: "a.txt", Operation: "edit", Bytes: 7, Replacements: 1, AfterSHA256: strings.Repeat("a", 64)}}
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, mutation: mutation, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.apply", "one", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+
		`,"mutation":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","operation":"edit","bytes":"7","replacements":1,`+
		`"afterSHA256":"`+mutation.AfterSHA256+`","resultRetention":"durable","redelivered":true}}`)
	owner.mutation = nil
	answers(t, call(t, methods, "computer.folder.apply", "two", bodies()["computer.folder.apply"]), `{"status":"done",`+shownState+`}`)
	want := service.ApplyCommand{Facts: told, OperationID: "operation", OldText: "a", NewText: "b"}
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
