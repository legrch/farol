package workspace

import (
	"context"
	"errors"
	"testing"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// held keeps the query of the last read and what it answers with.
type held struct {
	query workspacesvc.ReadFileQuery
	err   error
}

func (h *held) ReadFile(_ context.Context, query workspacesvc.ReadFileQuery) (*workspacesvc.ReadFileResult, error) {
	h.query = query
	if h.err != nil {
		return nil, h.err
	}
	return &workspacesvc.ReadFileResult{
		Text:  "text",
		Bytes: 4,
	}, nil
}

func TestReadAsksForTheFileAndAnswersUnderTheNamesOfItsRequest(t *testing.T) {
	owner := &held{}
	request := ReadRequest{
		OwnerID:       "o",
		SessionID:     "s",
		TaskID:        "t",
		TaskEpoch:     1,
		ParticipantID: "p",
		TurnID:        "u",
		Generation:    2,
		CallID:        "c",
		WorkspaceID:   "w",
		RelativePath:  "note.md",
	}
	out, err := New(owner).Read(context.Background(), request)
	if err != nil || *out != (ReadResponse{
		TaskID:       "t",
		TurnID:       "u",
		CallID:       "c",
		WorkspaceID:  "w",
		RelativePath: "note.md",
		Text:         "text",
		Bytes:        4,
	}) {
		t.Fatal(out, err)
	}
	if owner.query != (workspacesvc.ReadFileQuery{
		Expected: authority.Binding{
			Identity: authority.Identity{
				OwnerID:   "o",
				SessionID: "s",
				TaskID:    "t",
				TaskEpoch: 1,
			},
			ParticipantID: "p",
			TurnID:        "u",
		},
		WorkspaceID:  "w",
		RelativePath: "note.md",
	}) {
		t.Fatalf("asked %+v", owner.query)
	}
	owner.err = authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace")
	var failure *Failure
	if out, err := New(owner).Read(context.Background(), request); out != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_NOT_TEXT" || failure.Retry != "never" || failure.Source != "native-workspace" {
		t.Fatal(out, err)
	}
}
