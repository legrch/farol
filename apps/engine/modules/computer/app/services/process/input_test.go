package process

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

type pipeDouble struct {
	*commandfixture.CompletionChild
	writes int
	delay  func()
	err    error
}

func (p *pipeDouble) Input(context.Context, string, bool) error {
	p.OutsideGate()
	p.writes++
	if p.delay != nil {
		p.delay()
	}
	return p.err
}

// liveFull is a running full command of the harness's slot with an open input.
// Its collector waits for the test.
func liveFull(t *testing.T) (*connectorHarness, *commandcap.Attempt, *pipeDouble) {
	t.Helper()
	h, p, pipe, _ := liveHeld(t, func(*connectorHarness) {})
	return h, p, pipe
}

// liveHeld is liveFull with the verdict its collector waits for. arrange edits
// the harness before the command is admitted, which keeps the journal it finds.
func liveHeld(t *testing.T, arrange func(*connectorHarness)) (*connectorHarness, *commandcap.Attempt, *pipeDouble, chan error) {
	t.Helper()
	h := newConnectorHarness(t)
	arrange(h)
	commandfixture.FullGrant(h.owned.Lease.Execution)
	h.owned.Launch.Sealed = process.Seal{
		Digest: h.owned.Launch.Sealed.Digest,
		Full:   true,
		Write:  true,
		Cwd:    "/outside",
	}
	h.owned.Open(t)
	f := h.owned
	pipe := &pipeDouble{CompletionChild: f.Child}
	f.Launch.Child = pipe
	commandfixture.Start(t, f.S)
	h.slot.Level = authority.FullCommands
	h.slot.Lease = f.Lease
	child := holding(t, f.S)
	p, err := h.run(t, "operation", true, child, nil)
	if err != nil {
		t.Fatal(err)
	}
	return h, p, pipe, child.verdict
}

// free reports that no write holds the input of the command: a claim succeeds,
// and is given back unused.
func (h *connectorHarness) free(sequence uint32) bool {
	write, err := h.commands.Write(capabilityport.CommandWrite{
		OperationID:  "operation",
		Handle:       "owned-child",
		ConnectionID: h.slot.ConnectionID(),
		Sequence:     sequence,
	})
	if err != nil {
		return false
	}
	write.End(capabilityport.CommandEndParams{
		Sent:   false,
		Known:  false,
		Closed: false,
	})
	return true
}

func TestInputIsSequentialAndNeverReplaysUnknown(t *testing.T) {
	for _, lost := range []bool{false, true} {
		h, _, pipe := liveFull(t)
		commands := &spied{
			Commands: h.commands,
			pipe:     ended{open: true},
		}
		h.d.Commands = commands
		on := For(New(h.d), h.slot, nil)
		cmd := SendInputCommand{
			OperationID:      "operation",
			InputOperationID: "input",
			Handle:           pipe.Handle(),
			Text:             "one",
		}
		if lost {
			pipe.err = errors.New("lost")
		}
		out, err := on.SendInput(t.Context(), cmd)
		if lost != (err != nil) || !lost && out.NextSequence != 1 || pipe.writes != 1 {
			t.Fatal(out, err, pipe.writes)
		}
		cmd.InputOperationID = "another"
		if _, err := on.SendInput(t.Context(), cmd); err == nil || pipe.writes != 1 {
			t.Fatal("replayed input")
		}
		cmd.Sequence, cmd.Close, cmd.Text = 1, true, ""
		_, err = on.SendInput(t.Context(), cmd)
		if lost != (err != nil) || commands.pipe.open || pipe.writes != commands.pipe.sent {
			t.Fatal("incorrect EOF or fence", err)
		}
	}
}

func TestDrainWaitsForFinalInputDispositionAndKeepsOutput(t *testing.T) {
	for _, lost := range []bool{false, true} {
		h, p, pipe, verdict := liveHeld(t, func(h *connectorHarness) {
			h.journal = &commandfixture.Publisher{
				Journal: commandfixture.Journal{Reservation: h.owned.R},
				Digest:  strings.Repeat("c", 64),
				L:       &h.l.Held,
			}
			// No audit worker: the published output stays on the attempt.
			h.owner.Slots = make(chan struct{})
			h.compose()
		})
		commands := &spied{Commands: h.commands}
		h.d.Commands = commands
		h.c = New(h.d)
		entered, ack, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
		pipe.Mutate = func(_ int, o *process.Observation) { o.Supervisor = process.SupervisorExited }
		pipe.Stdout = []byte("kept")
		pipe.delay = func() { close(entered); <-ack }
		if lost {
			pipe.err = errors.New("lost")
		}
		pipe.BeforeCancel = func() { close(stopped) }
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		written, drained := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := For(h.c, h.slot, nil).SendInput(ctx, SendInputCommand{
				OperationID:      "operation",
				InputOperationID: "input",
				Handle:           pipe.Handle(),
				Text:             "last",
				Close:            true,
			})
			written <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("no write")
		}
		go func() { drained <- h.commands.DrainProcesses(ctx) }()
		select {
		case <-stopped:
		case <-ctx.Done():
			close(ack)
			t.Fatal("stop blocked by write")
		}
		verdict <- nil
		select {
		case <-p.CollectionDone():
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
		if !facts.Result || string(p.Result().Observation.Stdout) != "kept" || !facts.Published || commands.pipe.unknown != lost || facts.Unknown != lost || pipe.Cancels != 1 || pipe.writes != 1 {
			t.Fatal(facts, pipe.Cancels, pipe.writes)
		}
	}
}

func TestInputLosesSlotBeforeWrite(t *testing.T) {
	h, _, pipe := liveFull(t)
	stale := false
	h.slot.Stale = &stale
	h.d.Claim = consumeStub(func(string) error { stale = true; return nil })
	on := For(New(h.d), h.slot, nil)
	if _, err := on.SendInput(t.Context(), SendInputCommand{
		OperationID:      "operation",
		InputOperationID: "write",
		Handle:           pipe.Handle(),
		Text:             "one",
	}); err == nil || pipe.writes != 0 || !h.free(0) {
		t.Fatal("withdrawn slot sent input", err)
	}
}
