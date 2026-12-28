package folder

import (
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestObserveAsksUnderItsDeadline(t *testing.T) {
	mutation := &service.Mutation{OperationID: "operation", WorkspaceID: "workspace", ResultRetention: "durable", Redelivered: true,
		FolderWritten: capability.FolderWritten{RelativePath: "a.txt", Operation: "edit", Bytes: 7, Replacements: 1, AfterSHA256: strings.Repeat("a", 64)}}
	digest := strings.Repeat("b", 64)
	mutation.BeforeSHA256 = &digest
	owner := &recorder{outcome: service.Outcome{Status: service.Done}, mutation: mutation, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.observe", "one", bodies()["computer.folder.observe"]), `{"status":"done",`+shownState+
		`,"mutation":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","operation":"edit","bytes":"7","replacements":1,`+
		`"beforeSHA256":"`+digest+`",`+`"afterSHA256":"`+mutation.AfterSHA256+`","resultRetention":"durable","redelivered":true}}`)
	owner.mutation = nil
	answers(t, call(t, methods, "computer.folder.observe", "two", bodies()["computer.folder.observe"]), `{"status":"done",`+shownState+`}`)
	want := service.ObserveQuery{Facts: told, OperationID: "operation"}
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
