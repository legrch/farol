package relay

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestFixtureDrivesTheJoinsAndReadsTheTable(t *testing.T) {
	w := newWorld(t)
	f := FixtureOf(w.service())
	ctx := context.Background()
	selected, err := f.Bind(ctx, "bind", w.binding, &admission{w}, []string{"work"}, false)
	if err != nil || selected == nil {
		t.Fatal(err)
	}
	turn := &chatTurn{w: w, conversation: "one", binding: w.binding}
	request := capability.RelayInvocation{OperationID: "operation", Binding: w.binding, CallID: "call", WorkspaceID: "work"}
	content, call, again, err := f.Consult(ctx, turn, correlation(w.binding), request, "note.md", selected)
	if err != nil || content == nil || call == nil || again != selected {
		t.Fatal(err)
	}
	joined, recorded, err := f.Perform(ctx, turn, correlation(w.binding), request, mutation{w}, selected)
	if err != nil || !recorded || joined.Operation == nil || joined.Call == nil || joined.Route != selected || joined.Outcome == nil {
		t.Fatal(err)
	}
	if _, recorded, err = f.Perform(ctx, nil, nil, request, mutation{w}, nil); err == nil || recorded {
		t.Fatal("unrecorded join")
	}
	f.Settle("handle", "call")
	entry, ok := f.Entry("handle", "call")
	if _, missing := f.Entry("handle", "other"); !ok || !entry.Settled || entry.Attempted || entry.Call != nil || missing || f.Turns() != 0 {
		t.Fatal(entry)
	}
}
