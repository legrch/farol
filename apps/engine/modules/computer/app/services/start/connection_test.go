package start

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

type quietTunnel struct {
	capability.StartTunnel
	state tunnel.State
}

type lastSession struct {
	capability.StartSession
	last connector.Session
}

func (h lastSession) Last() connector.Session { return h.last }

func (t quietTunnel) State() tunnel.State { return t.state }

func TestTheConnectionIsAnsweredByTheStartOwner(t *testing.T) {
	ctx := context.Background()
	// The task under way is another's, so no signal looks further.
	slot := new(admission.Slot)
	if _, free := slot.Claim(); !free {
		t.Fatal("a new slot is held")
	}
	last := connector.Session{Binding: wire.Binding{RuntimeID: "r"}, Open: true}
	starts := Connection{Owner: New(Dependencies{Slot: slot, Session: lastSession{last: last}, Tunnel: quietTunnel{state: tunnel.State{Running: true, RuntimeGeneration: "r"}}})}
	if held := starts.State(); held != (connector.Process{Running: true, Runtime: "r", Session: last}) {
		t.Fatalf("%+v", held)
	}
	// Every event has its own signal of the supervision, and a closed one checks
	// nothing.
	signals := map[capability.ConnectionEvent]Signal{
		capability.ConnectionSuspended: suspended, capability.ConnectionResumed: resumed,
		capability.ConnectionChanging: invalidated, capability.ConnectionStopping: suppressed,
		capability.ConnectionClosed: closed, capability.ConnectionAbandoned: abandoned,
	}
	for event := capability.ConnectionSuspended; event <= capability.ConnectionAbandoned; event++ {
		if signal, told := events[event]; !told || signal != signals[event] {
			t.Fatal("no signal for", event)
		}
		starts.Signal(ctx, event)
	}
	if len(events) != len(signals) {
		t.Fatal(len(events))
	}
	if reports := starts.Observe(ctx); len(reports) != 0 {
		t.Fatal(reports)
	}
	got := answered(Outcome{Status: Unknown, Code: "C", Attempt: &Attempt{RequestID: "a", OperationID: "b", Unknown: true},
		Evidence: &Evidence{RuntimeGeneration: "r", ComputerGeneration: 2, BuildID: "d"}})
	if got.Status != connector.RecordUnknown || got.Code != "C" || *got.Attempt != (connection.Attempt{RequestID: "a", OperationID: "b", Unknown: true}) ||
		*got.Evidence != (connection.Evidence{RuntimeGeneration: "r", ComputerGeneration: 2, BuildID: "d"}) {
		t.Fatalf("%+v", got)
	}
	if none := silent(connector.RefusedUnknown); none.Status != connector.RecordUnknown || none.Code != "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" {
		t.Fatalf("%+v", none)
	}
}

func TestConnectionStartIntents(t *testing.T) {
	for _, test := range []struct {
		asked capability.ConnectionStart
		want  connector.StartIntent
	}{
		{capability.ConnectionStart{}, connector.StartByOwner},
		{capability.ConnectionStart{Repair: true}, connector.RepairByOwner},
		{capability.ConnectionStart{Held: true}, connector.StartWithKey},
		{capability.ConnectionStart{Held: true, Repair: true}, connector.RepairWithKey},
		{capability.ConnectionStart{Change: true}, connector.StartAfterChange},
		{capability.ConnectionStart{Change: true, Repair: true}, connector.RepairAfterChange},
	} {
		if got := connectionIntent(test.asked); got != test.want {
			t.Errorf("%+v: intent %d, want %d", test.asked, got, test.want)
		}
	}
}

func TestStateTellsAnEndedClientFromItsOwnedGroup(t *testing.T) {
	for _, exit := range []*tunnel.Exit{nil, {}, {Exited: true}} {
		starts := Connection{Owner: New(Dependencies{Slot: new(admission.Slot), Session: lastSession{}, Tunnel: quietTunnel{state: tunnel.State{Running: true, Exit: exit}}})}
		if got := starts.State(); !got.Running || got.Ended != (exit != nil) {
			t.Fatalf("%+v: %+v", exit, got)
		}
	}
}
