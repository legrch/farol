package folder

import (
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
)

func TestPrepareAnswersTheWaitingPreview(t *testing.T) {
	preview := &rules.Preview{OperationID: "operation", WorkspaceID: "workspace", RelativePath: "a.txt", Bytes: 7,
		BeforeSHA256: strings.Repeat("b", 64), ExpiresAt: "2026-12-23T10:00:00.000Z"}
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, preview: preview, facts: told}
	methods := served(t, owner)
	answers(t, call(t, methods, "computer.folder.prepare", "one", `{"workspaceId":"w"}`), `{"status":"done",`+shownState+
		`,"preview":{"operationId":"operation","workspaceId":"workspace","relativePath":"a.txt","bytes":"7","beforeSHA256":"`+preview.BeforeSHA256+`","expiresAt":"2026-12-23T10:00:00.000Z"}}`)
	owner.preview = nil
	answers(t, call(t, methods, "computer.folder.prepare", "two", `{"workspaceId":"w"}`), `{"status":"done",`+shownState+`}`)
	want := service.PrepareCommand{Facts: told, WorkspaceID: "w"}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) {
		t.Fatalf("%#v", owner.calls)
	}
}
