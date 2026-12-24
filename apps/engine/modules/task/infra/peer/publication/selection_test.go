package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/contracts/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	controlct "github.com/legrch/farol/apps/engine/modules/task/contracts/control"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/approval"
)

func TestSelectedReadsOnlyItsOwnSelection(t *testing.T) {
	codex, read := &codexclient.AuthoritySnapshot{}, &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}
	held := &Selection{Codex: codex, Read: read}
	if got := Selected(held); got.Codex != codex || got.Read != read {
		t.Fatal("selection", got)
	}
	var none *Selection
	for name, carried := range map[string]any{"no publication": nil, "nil selection": none, "another value": codex, "value": *held} {
		if got := Selected(carried); got != (Selection{}) {
			t.Fatal(name, got)
		}
	}
}

func TestNamedNeedsAnExactRead(t *testing.T) {
	codex := &codexclient.AuthoritySnapshot{}
	got, ref, err := Named(&Selection{Codex: codex, Read: &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}})
	if err != nil || got != codex || ref != (controlct.Reference{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(got, ref, err)
	}
	for name, carried := range map[string]any{"no publication": nil, "without a read": &Selection{Codex: codex}} {
		if _, ref, err := Named(carried); err != task.ErrUnavailable || ref != (controlct.Reference{}) {
			t.Fatal(name, ref, err)
		}
	}
}

// The join is given the grant of the published approval, and the publication
// carries exactly what it answered.
func TestCarryJoinsUnderTheApprovalsGrant(t *testing.T) {
	ctx := context.Background()
	approval := approvalct.Response{Generation: 9, ExpiresAt: time.Unix(1900000000, 0),
		Workspaces: []approvalct.Workspace{{WorkspaceID: "work", Root: "/work", Access: "write", GitCommonDirectory: "/git", HistoryApproved: true}},
		Excluded:   []string{"other"}}
	joined := &peer.TaskPublication{Binding: task.Binding{Model: "joined"}, HostGeneration: 4}
	read := &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}
	var given peer.TaskGrant
	var seen string
	answer := func(_ context.Context, facts string, grant peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		seen, given = facts, grant
		return joined, read, nil
	}
	out, err := Carry(ctx, answer, "facts", approval)
	carried := Selected(out)
	if err != nil || seen != "facts" || !reflect.DeepEqual(given, approvalpeer.Grant(approval)) || given.Generation != 9 ||
		carried.Codex == nil || *carried.Codex != *codexclient.Published(joined) || carried.Read != read {
		t.Fatal(out, err, seen, given)
	}
	// A publication without Task metadata still carries its empty selection.
	out, err = Carry(ctx, func(context.Context, string, peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		return nil, nil, nil
	}, "", approval)
	if held, ok := out.(*Selection); err != nil || !ok || *held != (Selection{}) {
		t.Fatal(out, err)
	}
	refused := errors.New("refused")
	out, err = Carry(ctx, func(context.Context, string, peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		return joined, read, refused
	}, "facts", approval)
	if out != nil || err != refused {
		t.Fatal("a refused join was carried", out, err)
	}
}
