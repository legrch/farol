package folder

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestListAnswersItsEntries(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, entries: []string{"a/", "b", "<&>", "c\xff"}}
	methods := served(t, owner)
	body := `{"workspaceId":"w","relativePath":"."}`
	answers(t, call(t, methods, "computer.folder.list", "", body),
		`{"status":"done","entries":["a/","b","\u003c\u0026\u003e","c�"],"truncated":true}`)
	// Nothing listed is an empty list.
	owner.outcome, owner.entries = connector.Outcome{Status: connector.RecordRefused, Code: "WORKSPACE_READ_FAILED"}, nil
	answers(t, call(t, methods, "computer.folder.list", "", body),
		`{"status":"refused","code":"WORKSPACE_READ_FAILED","entries":[],"truncated":false}`)
	want := service.ListQuery{WorkspaceID: "w", RelativePath: "."}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) || owner.reads != 0 {
		t.Fatalf("%#v", owner.calls)
	}
}
