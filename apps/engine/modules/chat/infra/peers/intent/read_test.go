package intent

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	workspacepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

func TestAFileIsReadAsTheAdmittedTurn(t *testing.T) {
	var asked workspacepeer.ReadRequest
	mint := func() (string, error) { return "call", nil }
	fetched := func(change func(*workspacepeer.ReadResponse), err error) *Client {
		return New(&recorded{}, func(_ context.Context, in workspacepeer.ReadRequest) (*workspacepeer.ReadResponse, error) {
			asked = in
			out := &workspacepeer.ReadResponse{
				TaskID:       in.TaskID,
				TurnID:       in.TurnID,
				CallID:       in.CallID,
				WorkspaceID:  in.WorkspaceID,
				RelativePath: in.RelativePath,
				Text:         "text",
				Bytes:        4,
			}
			change(out)
			return out, err
		}, mint)
	}
	keep := func(*workspacepeer.ReadResponse) {}
	got, err := fetched(keep, nil).Read(ctx, peerport.ReadParams{
		Receipt:   receipt,
		Workspace: "w",
		Path:      "note.md",
	})
	if err != nil || got != (peerport.ReadFile{
		Text:  "text",
		Bytes: 4,
	}) {
		t.Fatal(got, err)
	}
	if asked != (workspacepeer.ReadRequest{
		OwnerID:       "o",
		SessionID:     "s",
		TaskID:        "t",
		TaskEpoch:     1,
		ParticipantID: "p",
		TurnID:        "u",
		Generation:    2,
		CallID:        "call",
		WorkspaceID:   "w",
		RelativePath:  "note.md",
	}) {
		t.Fatal(asked)
	}
	refused := &workspacepeer.Failure{
		Code:   "WORKSPACE_NOT_TEXT",
		Source: "native-workspace",
		Retry:  "never",
	}
	if got, err := fetched(keep, refused).Read(ctx, peerport.ReadParams{
		Receipt:   receipt,
		Workspace: "w",
		Path:      "p",
	}); got != (peerport.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_NOT_TEXT" {
		t.Fatal(got, err)
	}
	excluded := &workspacepeer.Failure{
		Code:     "AUTHORITY_PATH_DENIED",
		Source:   "computer-approval",
		Retry:    "never",
		Excluded: true,
	}
	if got, err := fetched(keep, excluded).Read(ctx, peerport.ReadParams{
		Receipt:   receipt,
		Workspace: "w",
		Path:      "p",
	}); got != (peerport.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_PATH_EXCLUDED" {
		t.Fatal(got, err)
	}
	if got, err := fetched(keep, errLost).Read(ctx, peerport.ReadParams{
		Receipt:   receipt,
		Workspace: "w",
		Path:      "p",
	}); got != (peerport.ReadFile{}) || err != errLost {
		t.Fatal(got, err)
	}
	for _, cross := range []func(*workspacepeer.ReadResponse){
		func(r *workspacepeer.ReadResponse) { r.CallID = "other" }, func(r *workspacepeer.ReadResponse) { r.TaskID = "other" }, func(r *workspacepeer.ReadResponse) { r.RelativePath = "other" },
	} {
		if got, err := fetched(cross, nil).Read(ctx, peerport.ReadParams{
			Receipt:   receipt,
			Workspace: "w",
			Path:      "p",
		}); got != (peerport.ReadFile{}) || err != errCrossed {
			t.Fatal(got, err)
		}
	}
	if _, err := New(&recorded{}, nil, func() (string, error) { return "", errLost }).Read(ctx, peerport.ReadParams{
		Receipt:   receipt,
		Workspace: "w",
		Path:      "p",
	}); err != errLost {
		t.Fatal(err)
	}
}
