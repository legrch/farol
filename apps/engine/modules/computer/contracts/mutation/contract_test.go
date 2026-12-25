package mutation

import (
	"reflect"
	"strings"
	"testing"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

func TestAnOperationReachesTheServiceWhole(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for name, row := range map[string]struct {
		asked Operation
		want  mutationsvc.Operation
	}{
		"a new file":   {Write{RelativePath: "note.md", Content: "text"}, mutationsvc.Write{RelativePath: "note.md", Content: "text"}},
		"a rewrite":    {Write{RelativePath: "note.md", Content: "text", ExpectedSHA256: &hash}, mutationsvc.Write{RelativePath: "note.md", Content: "text", ExpectedSHA256: &hash}},
		"an edit":      {Edit{RelativePath: "note.md", Edits: []TextEdit{{"a", "b"}, {"c", "d"}}, ExpectedSHA256: hash}, mutationsvc.Edit{RelativePath: "note.md", Edits: []mutationsvc.TextEdit{{OldText: "a", NewText: "b"}, {OldText: "c", NewText: "d"}}, ExpectedSHA256: hash}},
		"a removal":    {Remove{RelativePath: "note.md", ExpectedSHA256: hash}, mutationsvc.Remove{RelativePath: "note.md", ExpectedSHA256: hash}},
		"no operation": {nil, nil},
	} {
		if got := toAppOperation(row.asked); !reflect.DeepEqual(got, row.want) {
			t.Errorf("%s: %+v, want %+v", name, got, row.want)
		}
	}
}

// What the caller changes afterwards does not reach the service.
func TestAnOperationIsCopied(t *testing.T) {
	hash, edits := strings.Repeat("a", 64), []TextEdit{{"old", "new"}}
	write, _ := toAppOperation(Write{ExpectedSHA256: &hash}).(mutationsvc.Write)
	edit, _ := toAppOperation(Edit{Edits: edits}).(mutationsvc.Edit)
	hash, edits[0].NewText = "moved", "moved"
	if *write.ExpectedSHA256 != strings.Repeat("a", 64) || edit.Edits[0].NewText != "new" {
		t.Fatal("the service sees the caller's memory", *write.ExpectedSHA256, edit.Edits)
	}
}

func TestAFailureSaysItsCodeAndItsSource(t *testing.T) {
	if got := (&Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: "never"}).Error(); got != "AUTHORITY_PATH_DENIED (task-grant)" {
		t.Fatal(got)
	}
}
