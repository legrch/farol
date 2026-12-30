package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type pipeDouble struct {
	*ownedCompletionDouble
	writes int
	err    error
}

func (p *pipeDouble) Input(context.Context, string, bool) error {
	p.outsideGate()
	p.writes++
	return p.err
}

func liveFull(t *testing.T) (*connectorHarness, *Attempt, *pipeDouble) {
	t.Helper()
	h := newConnectorHarness(t)
	f := h.owned
	fullGrant(f.lease.execution)
	f.launch.seal = Seal{Digest: f.launch.seal.Digest, Full: true, Write: true, Cwd: "/outside"}
	f.s.intent.Seal = f.launch.seal
	pipe := &pipeDouble{ownedCompletionDouble: f.child}
	f.launch.child = pipe
	start(t, f.s)
	h.slot.commands = authority.FullCommands
	h.slot.lease = f.lease
	p := Fixture{Owner: h.slot, Origin: connectorScopeDouble(), Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
	p.full, p.inputOpen, p.handle = true, true, pipe.Handle()
	h.stage("operation", p, false)
	return h, p, pipe
}

func TestInputIsSequentialAndNeverReplaysUnknown(t *testing.T) {
	for _, lost := range []bool{false, true} {
		h, p, pipe := liveFull(t)
		on := For(h.c, h.slot, nil)
		cmd := InputCommand{OperationID: "operation", InputOperationID: "input", Handle: p.handle, Text: "one"}
		if lost {
			pipe.err = errors.New("lost")
		}
		out, err := on.Input(t.Context(), cmd)
		if lost != (err != nil) || !lost && out.NextSequence != 1 || pipe.writes != 1 {
			t.Fatal(out, err, pipe.writes)
		}
		cmd.InputOperationID = "another"
		if _, err := on.Input(t.Context(), cmd); err == nil || pipe.writes != 1 {
			t.Fatal("replayed input")
		}
		cmd.Sequence, cmd.Close, cmd.Text = 1, true, ""
		_, err = on.Input(t.Context(), cmd)
		if lost != (err != nil) || p.inputOpen || pipe.writes != int(p.sequence) {
			t.Fatal("incorrect EOF or fence", err)
		}
	}
}
