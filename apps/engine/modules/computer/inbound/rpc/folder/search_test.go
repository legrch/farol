package folder

import (
	"reflect"
	"testing"

	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestSearchAnswersItsMatches(t *testing.T) {
	owner := &recorder{outcome: connector.Outcome{Status: connector.RecordDone}, matches: []folder.Match{
		{Path: "a", Line: 3, Text: "x", Truncated: true}, {Path: "b\xff", Line: 18446744073709551615, Text: "y\xfe"}}}
	methods := served(t, owner)
	body := `{"workspaceId":"w","relativePath":".","pattern":"x"}`
	answers(t, call(t, methods, "computer.folder.search", "", body), `{"status":"done","matches":[`+
		`{"path":"a","line":"3","text":"x","truncated":true},`+
		`{"path":"b�","line":"18446744073709551615","text":"y�","truncated":false}],"resultLimited":false,"scanLimited":true}`)
	owner.matches = nil
	answers(t, call(t, methods, "computer.folder.search", "", body), `{"status":"done","matches":[],"resultLimited":false,"scanLimited":false}`)
	want := foldersvc.SearchQuery{WorkspaceID: "w", RelativePath: ".", Pattern: "x"}
	if !reflect.DeepEqual(owner.calls, []any{want, want}) || owner.reads != 0 {
		t.Fatalf("%#v", owner.calls)
	}
}
