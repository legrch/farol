package intent

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

func TestAFileIsReadAsTheAdmittedTurn(t *testing.T) {
	var asked workspace.ReadRequest
	mint := func() (string, error) { return "call", nil }
	fetched := func(change func(*workspace.ReadResponse), err error) *Client {
		return New(&recorded{}, func(_ context.Context, in workspace.ReadRequest) (*workspace.ReadResponse, error) {
			asked = in
			out := &workspace.ReadResponse{TaskID: in.TaskID, TurnID: in.TurnID, CallID: in.CallID, WorkspaceID: in.WorkspaceID, RelativePath: in.RelativePath, Text: "text", Bytes: 4}
			change(out)
			return out, err
		}, mint)
	}
	keep := func(*workspace.ReadResponse) {}
	got, err := fetched(keep, nil).Read(ctx, receipt, "w", "note.md")
	if err != nil || got != (peer.ReadFile{Text: "text", Bytes: 4}) {
		t.Fatal(got, err)
	}
	if asked != (workspace.ReadRequest{OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: 1, ParticipantID: "p", TurnID: "u", Generation: 2, CallID: "call", WorkspaceID: "w", RelativePath: "note.md"}) {
		t.Fatal(asked)
	}
	refused := &workspace.Failure{Code: "WORKSPACE_NOT_TEXT", Source: "native-workspace", Retry: "never"}
	if got, err := fetched(keep, refused).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_NOT_TEXT" {
		t.Fatal(got, err)
	}
	excluded := &workspace.Failure{Code: "AUTHORITY_PATH_DENIED", Source: "computer-approval", Retry: "never", Excluded: true}
	if got, err := fetched(keep, excluded).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || failure.Of(err) != failure.Refused || err.Error() != "WORKSPACE_PATH_EXCLUDED" {
		t.Fatal(got, err)
	}
	if got, err := fetched(keep, errLost).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || err != errLost {
		t.Fatal(got, err)
	}
	for _, cross := range []func(*workspace.ReadResponse){
		func(r *workspace.ReadResponse) { r.CallID = "other" }, func(r *workspace.ReadResponse) { r.TaskID = "other" }, func(r *workspace.ReadResponse) { r.RelativePath = "other" },
	} {
		if got, err := fetched(cross, nil).Read(ctx, receipt, "w", "p"); got != (peer.ReadFile{}) || err != errCrossed {
			t.Fatal(got, err)
		}
	}
	if _, err := New(&recorded{}, nil, func() (string, error) { return "", errLost }).Read(ctx, receipt, "w", "p"); err != errLost {
		t.Fatal(err)
	}
}
