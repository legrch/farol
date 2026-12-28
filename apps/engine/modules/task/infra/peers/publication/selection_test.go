package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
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

// joinFunc answers what one publication carries.
type joinFunc func(context.Context, *peer.TaskPublicationFacts, peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error)

func (f joinFunc) Joined(ctx context.Context, facts *peer.TaskPublicationFacts, grant peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
	return f(ctx, facts, grant)
}

// The join is given the facts value for value and the grant of the published
// approval, and the publication carries exactly what it answered.
func TestCarryJoinsUnderTheApprovalsGrant(t *testing.T) {
	ctx := context.Background()
	approval := approvalct.Response{Generation: 9, ExpiresAt: time.Unix(1900000000, 0),
		Workspaces: []approvalct.Workspace{{WorkspaceID: "work", Root: "/work", Access: "write", GitCommonDirectory: "/git", HistoryApproved: true}},
		Excluded:   []string{"other"}}
	joined := &peer.TaskPublication{Binding: task.Binding{Model: "joined"}, HostGeneration: 4}
	read := &peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}
	var given peer.TaskGrant
	var seen *peer.TaskPublicationFacts
	carrier := Carrier{Join: joinFunc(func(_ context.Context, facts *peer.TaskPublicationFacts, grant peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		seen, given = facts, grant
		return joined, read, nil
	})}
	out, err := carrier.Carry(ctx, &sourcect.Facts{Settings: []byte("facts"), NowMillis: 5, Controls: &sourcect.Controls{ExecutableSHA256: "executable", MessageLacking: true,
		Message: &sourcect.Control{Kind: "message", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}}, approval)
	carried := Selected(out)
	want := &peer.TaskPublicationFacts{Snapshot: []byte("facts"), NowMillis: 5, Controls: &peer.TaskPublicationControls{ExecutableSHA256: "executable", MessageLacking: true,
		Message: &peer.TaskPublicationControl{Kind: "message", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}}
	if err != nil || !reflect.DeepEqual(seen, want) || !reflect.DeepEqual(given, approvalpeer.Grant(approval)) || given.Generation != 9 ||
		carried.Codex == nil || *carried.Codex != *codexclient.Published(joined) || carried.Read != read {
		t.Fatal(out, err, seen, given)
	}
	if _, err := carrier.Carry(ctx, &sourcect.Facts{}, approval); err != nil || seen.Controls != nil {
		t.Fatal("a measurement was invented", seen, err)
	}
	// A publication without Task metadata still carries its empty selection.
	none := Carrier{Join: joinFunc(func(_ context.Context, facts *peer.TaskPublicationFacts, _ peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		if facts != nil {
			t.Error("omitted facts were invented")
		}
		return nil, nil, nil
	})}
	out, err = none.Carry(ctx, nil, approval)
	if held, ok := out.(*Selection); err != nil || !ok || *held != (Selection{}) {
		t.Fatal(out, err)
	}
	refused := errors.New("refused")
	out, err = Carrier{Join: joinFunc(func(context.Context, *peer.TaskPublicationFacts, peer.TaskGrant) (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
		return joined, read, refused
	})}.Carry(ctx, nil, approval)
	if out != nil || err != refused {
		t.Fatal("a refused join was carried", out, err)
	}
}
