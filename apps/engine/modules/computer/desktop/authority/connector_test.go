package authority

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

// owners are the tunnel, the session and the start owner of a connector.
type owners struct {
	tunnel client.TunnelState
	state  app.StateResult
	halted app.HaltResult
	asked  app.HaltCommand
	idle   app.StopIdleResult
	err    error
	// unbound: no session is open.
	unbound bool
	// idling runs inside StopIdle.
	idling func()
}

func (o *owners) State(context.Context, app.StateQuery) (*app.StateResult, error) {
	return &o.state, o.err
}
func (o *owners) Halt(_ context.Context, command app.HaltCommand) (*app.HaltResult, error) {
	o.asked = command
	return &o.halted, o.err
}
func (o *owners) StopIdle(context.Context, app.StopIdleCommand) (*app.StopIdleResult, error) {
	if o.idling != nil {
		o.idling()
	}
	return &o.idle, o.err
}
func (o *owners) Binding() (domain.Binding, bool) {
	return domain.Binding{RuntimeID: "runtime"}, !o.unbound
}

type running struct{ o *owners }

func (r running) State() client.TunnelState { return r.o.tunnel }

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
	o.state, o.err = app.StateResult{}, errors.New("unknown")
	if !c.Starting() || !c.Unresolved() {
		t.Fatal("silence read as idle")
	}
}

func TestAHaltIsConfirmedOrAnError(t *testing.T) {
	revision := capability.StartRevision{Lifetime: "host", Stop: 2}
	o := &owners{halted: app.HaltResult{Revision: revision, Closure: capability.SessionClosure{Closed: true,
		OperationID: "close", Digest: "digest", Recovery: "settled",
		Binding: domain.Binding{BackendGeneration: "backend", RuntimeID: "runtime"}}}}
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
	o.halted.Closure = capability.SessionClosure{}
	if _, err := c.Halt(context.Background(), halt); err != nil || ended != 1 {
		t.Fatal(err, ended)
	}
}

func TestAnIdleStopIsNotAskedConfirmedOrAnError(t *testing.T) {
	o := &owners{}
	var ended []bool
	c := Connector{Starts: o, Session: o, Ended: func(live bool) { ended = append(ended, live) }}
	for answer, want := range map[app.StopIdleResult]struct{ asked, failed bool }{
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
	o.idle, ended = app.StopIdleResult{Asked: true, Confirmed: true}, nil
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
	capability.ExecutionLifecycle
	capability.AuthorityRecords
}

func (around) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }
func (around) HasUnconfirmedStop(context.Context) (bool, error)   { return false, nil }
func (around) Current(context.Context) *document.Object           { return nil }
func (around) Closed() bool                                       { return false }
func (around) AgentActive() bool                                  { return false }
func (around) SetAgentActive(bool)                                {}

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
		o := &owners{idle: app.StopIdleResult{Asked: true, Confirmed: true}, idling: func() { check("stop") }}
		changes := service.New(service.Dependencies{Records: around{}, Stops: around{}, Lifecycle: around{}, Desktop: around{},
			Connector: Connector{Tunnel: running{o}, Slot: slot, Session: o, Starts: o, Ended: func(bool) {}}})
		result, err := changes.Change(context.Background(), service.ChangeCommand{Command: document.New(document.Pair{Key: "kind", Value: kind}),
			Apply: func(context.Context) (capability.Recorded, error) {
				check("change")
				return capability.Recorded{Status: capability.RecordDone}, nil
			}})
		if err != nil || result.Status != service.Done || slot.Busy() ||
			len(seen) != 2 || seen["stop"] != admitted || seen["change"] != admitted {
			t.Fatal(kind, result, err, seen, slot.Busy())
		}
	}
}
