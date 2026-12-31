package start

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

// owners are the tunnel, the session and the start owner of a connector.
type owners struct {
	tunnel tunnel.State
	state  StateResult
	halted HaltResult
	asked  capability.OriginalHalt
	idle   StopIdleResult
	err    error
	// unbound: no session is open.
	unbound bool
	// idling runs inside StopIdle.
	idling func()
}

func (o *owners) State(context.Context, StateQuery) (*StateResult, error) {
	return &o.state, o.err
}
func (o *owners) forHalt(admit func(context.Context) bool) halter {
	o.asked.Admit = admit
	return o
}
func (o *owners) Halt(_ context.Context, command HaltCommand) (*HaltResult, error) {
	o.asked.Parent = command.Parent
	return &o.halted, o.err
}
func (o *owners) StopIdle(context.Context, StopIdleCommand) (*StopIdleResult, error) {
	if o.idling != nil {
		o.idling()
	}
	return &o.idle, o.err
}
func (o *owners) Binding() (wire.Binding, bool) {
	return wire.Binding{RuntimeID: "runtime"}, !o.unbound
}

type running struct{ o *owners }

func (r running) State() tunnel.State { return r.o.tunnel }

func TestTheConnectorIsAskedOfItsOwners(t *testing.T) {
	o := &owners{}
	c := Connector{Tunnel: running{o}, Slot: &admission.Slot{}, Session: o, Starts: o}
	if c.Running() || c.Busy() || c.Starting() || c.Unresolved() {
		t.Fatal("an idle connector")
	}
	o.tunnel.Running, o.state.Starting, o.state.Unresolved = true, true, true
	if !c.Running() || !c.Starting() || !c.Unresolved() {
		t.Fatal("what its owners say")
	}
	release, ok := c.Claim()
	if !ok || !c.Busy() {
		t.Fatal("the slot was not claimed")
	}
	release()
	if binding, bound := c.Binding(); !bound || binding.RuntimeID != "runtime" || c.Busy() {
		t.Fatal(binding, bound)
	}
	// An owner that cannot say is busy and unresolved.
	o.state, o.err = StateResult{}, errors.New("unknown")
	if !c.Starting() || !c.Unresolved() {
		t.Fatal("silence read as idle")
	}
}

func TestAHaltIsConfirmedOrAnError(t *testing.T) {
	revision := connector.StartRevision{Lifetime: "host", Stop: 2}
	o := &owners{halted: HaltResult{Revision: revision, Closure: connector.Closure{Closed: true,
		OperationID: "close", Digest: "digest", Recovery: "settled",
		Binding: wire.Binding{BackendGeneration: "backend", RuntimeID: "runtime"}}}}
	ended := 0
	c := Connector{Starts: o, Ended: func(live bool) {
		if live {
			ended++
		}
	}}
	halt := capability.OriginalHalt{Parent: "parent", Admit: func(context.Context) bool { return true }}
	if got, err := c.Halt(context.Background(), halt); !errors.Is(err, errStopUnconfirmed) || got != (capability.Halted{}) || ended != 0 {
		t.Fatal(got, err, ended)
	}
	o.halted.Confirmed = true
	got, err := c.Halt(context.Background(), halt)
	want := capability.Halted{Revision: revision, Closure: capability.Closure{Closed: true, OperationID: "close",
		Digest: "digest", BackendGeneration: "backend", RuntimeID: "runtime"}}
	if err != nil || got != want || o.asked.Parent != "parent" || o.asked.Admit == nil || ended != 1 {
		t.Fatal(got, err, o.asked.Parent, ended)
	}
	// One that closed no session ended no live connector.
	o.halted.Closure = connector.Closure{}
	if _, err := c.Halt(context.Background(), halt); err != nil || ended != 1 {
		t.Fatal(err, ended)
	}
}

func TestAnIdleStopIsNotAskedConfirmedOrAnError(t *testing.T) {
	o := &owners{}
	var ended []bool
	c := Connector{Starts: o, Session: o, Ended: func(live bool) { ended = append(ended, live) }}
	for answer, want := range map[StopIdleResult]struct{ asked, failed bool }{
		{}:                             {},
		{Asked: true}:                  {asked: true, failed: true},
		{Asked: true, Confirmed: true}: {asked: true},
	} {
		o.idle = answer
		if asked, err := c.StopIdle(context.Background()); asked != want.asked || (err != nil) != want.failed {
			t.Fatal(answer, asked, err)
		}
	}
	// Only the confirmed one ended anything: the session of a client that died.
	if !slices.Equal(ended, []bool{true}) {
		t.Fatal(ended)
	}
	o.idle, ended = StopIdleResult{Asked: true, Confirmed: true}, nil
	for _, o.unbound = range []bool{false, true} {
		if _, err := c.StopIdle(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(ended, []bool{true, false}) {
		t.Fatal(ended)
	}
}

// around is what else a change over an idle connector asks.
type around struct {
	capability.OriginalStops
	capability.Admissions
	capability.ExecutionLifecycle
	capability.AuthorityRecords
}

func (around) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }
func (around) HasUnconfirmedStop(context.Context) (bool, error)   { return false, nil }
func (around) Current(context.Context) *document.Object           { return nil }
func (around) Facts() host.Facts                                  { return host.Facts{} }

// Over the real slot no check begins from the Stop of an idle connector to the
// end of the change, but for the one that a verification of a folder is.
func TestNoCheckBeginsBesideAChangeOverAnIdleConnector(t *testing.T) {
	for kind, admitted := range map[string]bool{"computer.rename": false, "computer.verify-workspace": true} {
		slot, seen := &admission.Slot{}, map[string]bool{}
		check := func(at string) {
			release, ok := slot.Check()
			if ok {
				release()
			}
			seen[at] = ok
		}
		o := &owners{idle: StopIdleResult{Asked: true, Confirmed: true}, idling: func() { check("stop") }}
		changes := service.New(service.Dependencies{Records: around{}, Stops: around{}, Lifecycle: around{}, Desktop: around{},
			Connector: Connector{Tunnel: running{o}, Slot: slot, Session: o, Starts: o, Ended: func(bool) {}}})
		result, err := (service.Writer{Authority: changes,
			Apply: func(context.Context) (connector.Recorded, error) {
				check("change")
				return connector.Recorded{Status: connector.RecordDone}, nil
			}}).Change(context.Background(), service.ChangeCommand{Command: document.New(document.Pair{Key: "kind", Value: kind})})
		if err != nil || result.Status != service.Done || slot.Busy() ||
			len(seen) != 2 || seen["stop"] != admitted || seen["change"] != admitted {
			t.Fatal(kind, result, err, seen, slot.Busy())
		}
	}
}
