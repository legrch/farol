package process

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type pipeDouble struct {
	*ownedCompletionDouble
	writes int
	delay  func()
	err    error
}

func (p *pipeDouble) Input(context.Context, string, bool) error {
	p.outsideGate()
	p.writes++
	if p.delay != nil {
		p.delay()
	}
	return p.err
}

func liveFull(t *testing.T) (*connectorHarness, *Attempt, *pipeDouble) {
	t.Helper()
	h := newConnectorHarness(t)
	fullGrant(h.owned.lease.execution)
	h.owned.launch.seal = processdomain.Seal{Digest: h.owned.launch.seal.Digest, Full: true, Write: true, Cwd: "/outside"}
	h.owned.open(t)
	f := h.owned
	pipe := &pipeDouble{ownedCompletionDouble: f.child}
	f.launch.child = pipe
	start(t, f.s)
	h.slot.commands = authority.FullCommands
	h.slot.lease = f.lease
	p := staged{Owner: h.slot, Origin: connectorScopeDouble(), Service: f.s, CollectionDone: make(chan struct{})}.Attempt()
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

func TestDrainWaitsForFinalInputDispositionAndKeepsOutput(t *testing.T) {
	for _, lost := range []bool{false, true} {
		h, p, pipe := liveFull(t)
		publisher := &publisherDouble{digest: strings.Repeat("c", 64), l: h.l}
		h.d.Journal = publisher
		h.c = NewConnector(h.d)
		entered, ack, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
		pipe.mutate = func(_ int, o *processdomain.Observation) { o.Supervisor = processdomain.SupervisorExited }
		pipe.stdout = []byte("kept")
		p.auditOnce = nil
		pipe.delay = func() { close(entered); <-ack }
		if lost {
			pipe.err = errors.New("lost")
		}
		pipe.beforeCancel = func() { close(stopped) }
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		written, drained := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := For(h.c, h.slot, nil).Input(ctx, InputCommand{OperationID: "operation", InputOperationID: "input", Handle: p.handle, Text: "last", Close: true})
			written <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("no write")
		}
		go func() { _, err := h.c.Drain(ctx, DrainCommand{}); drained <- err }()
		select {
		case <-stopped:
		case <-ctx.Done():
			close(ack)
			t.Fatal("stop blocked by write")
		}
		go h.c.collect(p, h.owned.s, "operation")
		select {
		case <-p.collectionDone:
			close(ack)
			<-written
			<-drained
			t.Fatal("collection ended before input")
		case <-time.After(30 * time.Millisecond):
		}
		close(ack)
		if err := <-written; (err != nil) != lost {
			t.Fatal(err)
		}
		if err := <-drained; (err != nil) != lost {
			t.Fatal("retirement", err, lost)
		}
		facts := p.Process()
		if !facts.Result || string(p.execution.Result.Observation.Stdout) != "kept" || !facts.Published || p.inputUnknown != lost || facts.Unknown != lost || pipe.cancels != 1 || pipe.writes != 1 {
			t.Fatal(facts, pipe.cancels, pipe.writes)
		}
	}
}

func TestInputLosesSlotBeforeWrite(t *testing.T) {
	h, p, pipe := liveFull(t)
	stale := false
	h.slot.stale = &stale
	h.d.Claim = func(string) error { stale = true; return nil }
	on := For(NewConnector(h.d), h.slot, nil)
	if _, err := on.Input(t.Context(), InputCommand{OperationID: "operation", InputOperationID: "write", Handle: p.handle, Text: "one"}); err == nil || pipe.writes != 0 || p.inputDone != nil {
		t.Fatal("withdrawn slot sent input", err)
	}
}
