package authority

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	app "github.com/legrch/farol/modules/computer/app/services/start"
	domain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
)

// owners are the tunnel, the session and the start owner of a connector.
type owners struct {
	tunnel client.TunnelState
	state  app.StateResult
	halted app.HaltResult
	asked  app.HaltCommand
	idle   app.StopIdleResult
	err    error
}

func (o *owners) State(context.Context, app.StateQuery) (*app.StateResult, error) {
	return &o.state, o.err
}
func (o *owners) Halt(_ context.Context, command app.HaltCommand) (*app.HaltResult, error) {
	o.asked = command
	return &o.halted, o.err
}
func (o *owners) StopIdle(context.Context, app.StopIdleCommand) (*app.StopIdleResult, error) {
	return &o.idle, o.err
}
func (o *owners) Binding() (domain.Binding, bool) {
	return domain.Binding{RuntimeID: "runtime"}, true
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
	c := Connector{Starts: o}
	halt := capability.OriginalHalt{Parent: "parent", Admit: func(context.Context) bool { return true }}
	if got, err := c.Halt(context.Background(), halt); !errors.Is(err, errStopUnconfirmed) || got != (capability.Halted{}) {
		t.Fatal(got, err)
	}
	o.halted.Confirmed = true
	got, err := c.Halt(context.Background(), halt)
	want := capability.Halted{Revision: revision, Closure: capability.Closure{Closed: true, OperationID: "close",
		Digest: "digest", BackendGeneration: "backend", RuntimeID: "runtime"}}
	if err != nil || got != want || o.asked.Parent != "parent" || o.asked.Admit == nil {
		t.Fatal(got, err, o.asked.Parent)
	}
}

func TestAnIdleStopIsNotAskedConfirmedOrAnError(t *testing.T) {
	o := &owners{}
	c := Connector{Starts: o}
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
}
