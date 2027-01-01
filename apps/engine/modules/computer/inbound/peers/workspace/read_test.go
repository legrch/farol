package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// held keeps the query of the last read and what it answers with.
type held struct {
	query workspace.ReadQuery
	err   error
}

func (h *held) Read(_ context.Context, query workspace.ReadQuery) (*workspace.ReadResult, error) {
	h.query = query
	if h.err != nil {
		return nil, h.err
	}
	return &workspace.ReadResult{Text: "text", Bytes: 4}, nil
}

func TestReadAsksForTheFileAndAnswersUnderTheNamesOfItsRequest(t *testing.T) {
	owner := &held{}
	request := ReadRequest{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: 1, ParticipantID: "p", TurnID: "u", Generation: 2, CallID: "c", WorkspaceID: "w", RelativePath: "note.md"}
	out, err := New(owner).Read(context.Background(), request)
	if err != nil || *out != (ReadResponse{TaskID: "t", TurnID: "u", CallID: "c", WorkspaceID: "w", RelativePath: "note.md", Text: "text", Bytes: 4}) {
		t.Fatal(out, err)
	}
	if owner.query != (workspace.ReadQuery{Expected: authority.Binding{Identity: authority.Identity{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: 1}, ParticipantID: "p", TurnID: "u"}, WorkspaceID: "w", RelativePath: "note.md"}) {
		t.Fatalf("asked %+v", owner.query)
	}
	owner.err = authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace")
	var failure *Failure
	if out, err := New(owner).Read(context.Background(), request); out != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_NOT_TEXT" || failure.Retry != "never" || failure.Source != "native-workspace" {
		t.Fatal(out, err)
	}
}
