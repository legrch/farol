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

func TestObserveAsksUnderItsDeadline(t *testing.T) {
	written := &folder.Mutation{
		OperationID:     "operation",
		WorkspaceID:     "workspace",
		ResultRetention: "durable",
		Redelivered:     true,
		Receipt: mutation.Receipt{
			RelativePath: "a.txt",
			Operation:    "edit",
			Bytes:        7,
			Replacements: 1,
			AfterSHA256:  strings.Repeat("a", 64),
		},
	}
	digest := strings.Repeat("b", 64)
	written.BeforeSHA256 = &digest
	owner := &recorder{
		outcome:  connector.Outcome{Status: connector.RecordDone},
		mutation: written,
		offered:  "operation",
	}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.observe", "one", bodies()["computer.folder.observe"]), `{"status":"done",`+shownState+
		`,"mutation":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","operation":"edit","bytes":"7","replacements":1,`+
		`"beforeSHA256":"`+digest+`",`+`"afterSHA256":"`+written.AfterSHA256+`","resultRetention":"durable","redelivered":true},"offered":"operation"}`)
	owner.mutation = nil
	owner.offered = ""
	answers(t, call(t, methods, "computer.folder.observe", "two", bodies()["computer.folder.observe"]), `{"status":"done",`+shownState+`}`)
	want := foldersvc.ObserveFolderCommand{OperationID: "operation"}
	if !owner.bounded || !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
