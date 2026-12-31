package folder

import (
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestPreviewNamesTheChosenFile(t *testing.T) {
	preview := &rules.Preview{OperationID: "operation", WorkspaceID: "workspace", RelativePath: "a.txt", Bytes: 7,
		BeforeSHA256: strings.Repeat("b", 64), ExpiresAt: "2026-12-23T10:00:00.000Z"}
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, preview: preview, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.preview", "one", `{"workspaceId":"w","answer":"chosen","path":"/root/a.txt"}`), `{"status":"done",`+shownState+
		`,"preview":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","bytes":"7","beforeSHA256":"`+preview.BeforeSHA256+`","expiresAt":"2026-12-23T10:00:00.000Z"}}`)
	owner.preview = nil
	answers(t, call(t, methods, "computer.folder.preview", "two", `{"workspaceId":"w","answer":"chosen","path":"/root/a.txt"}`), `{"status":"done",`+shownState+`}`)
	want := service.PreviewCommand{WorkspaceID: "w", Answer: rules.PickChosen, Path: "/root/a.txt"}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
