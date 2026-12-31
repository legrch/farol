package folder

import (
	"reflect"
	"strings"
	"testing"

	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestPreviewNamesTheChosenFile(t *testing.T) {
	preview := &folder.Preview{OperationID: "operation", WorkspaceID: "workspace", RelativePath: "a.txt", Bytes: 7,
		BeforeSHA256: strings.Repeat("b", 64), ExpiresAt: "2026-12-23T10:00:00.000Z"}
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, preview: preview, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.preview", "one", `{"workspaceId":"w","answer":"chosen","path":"/root/a.txt"}`), `{"status":"done",`+shownState+
		`,"preview":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","bytes":"7","beforeSHA256":"`+preview.BeforeSHA256+`","expiresAt":"2026-12-23T10:00:00.000Z"}}`)
	owner.preview = nil
	answers(t, call(t, methods, "computer.folder.preview", "two", `{"workspaceId":"w","answer":"chosen","path":"/root/a.txt"}`), `{"status":"done",`+shownState+`}`)
	want := foldersvc.PreviewCommand{WorkspaceID: "w", Answer: folder.PickChosen, Path: "/root/a.txt"}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
