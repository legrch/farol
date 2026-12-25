package mutation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestCheckSummarizesWithoutContentOrSharedHash(t *testing.T) {
	hash := strings.Repeat("a", 64)
	query := CheckQuery{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", ParticipantID: "main", TurnID: "turn", CallID: "call", WorkspaceID: "work", Operation: Write{RelativePath: "note.md", Content: "text", ExpectedSHA256: &hash}}
	for kind, operation := range map[string]Operation{
		"workspace.write":  query.Operation,
		"workspace.edit":   Edit{RelativePath: "note.md", ExpectedSHA256: hash, Edits: []TextEdit{{OldText: "a", NewText: "b"}}},
		"workspace.remove": Remove{RelativePath: "note.md", ExpectedSHA256: hash},
	} {
		request := query
		request.Operation = operation
		out, err := (&Service{}).Check(context.Background(), request)
		if err != nil || out.Operation.Kind != kind || out.RelativePath != "note.md" || out.Operation.RelativePath != "note.md" || *out.Operation.ExpectedSHA256 != strings.Repeat("a", 64) {
			t.Fatalf("%s: %#v %v", kind, out, err)
		}
	}
	out, err := (&Service{}).Check(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	hash = strings.Repeat("b", 64)
	if *out.Operation.ExpectedSHA256 != strings.Repeat("a", 64) {
		t.Fatal("summary shares the request's hash")
	}
}

func TestCheckRefusesUnboundedIdentityAndInvalidInput(t *testing.T) {
	valid := CheckQuery{OperationID: "operation", OwnerID: "owner", SessionID: "session", TaskID: "task", ParticipantID: "main", TurnID: "turn", CallID: "call", WorkspaceID: "work", Operation: Write{RelativePath: "note.md", Content: "text"}}
	for name, change := range map[string]func(*CheckQuery){
		"owner":      func(q *CheckQuery) { q.OwnerID = strings.Repeat("x", 81) },
		"call":       func(q *CheckQuery) { q.CallID = "" },
		"epoch":      func(q *CheckQuery) { q.TaskEpoch = 1 << 53 },
		"generation": func(q *CheckQuery) { q.Generation = 1 << 53 },
		"operation":  func(q *CheckQuery) { q.Operation = nil },
		"path":       func(q *CheckQuery) { q.Operation = Write{RelativePath: "../escape"} },
	} {
		request := valid
		change(&request)
		out, err := (&Service{}).Check(context.Background(), request)
		var failure *authority.Failure
		if out != nil || !errors.As(err, &failure) {
			t.Fatalf("%s: %#v %v", name, out, err)
		}
	}
}
