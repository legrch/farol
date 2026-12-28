package start

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

type quietTunnel struct {
	capability.StartTunnel
	state client.TunnelState
}

type lastSession struct {
	capability.StartSession
	last connector.Session
}

func (h lastSession) Last() connector.Session { return h.last }

func (t quietTunnel) State() client.TunnelState { return t.state }

func TestTheConnectionIsAnsweredByTheStartOwner(t *testing.T) {
	ctx := context.Background()
	// The task under way is another's, so no signal looks further.
	slot := new(admission.Slot)
	if _, free := slot.Claim(); !free {
		t.Fatal("a new slot is held")
	}
	last := connector.Session{Binding: connector.Binding{RuntimeID: "r"}, Open: true}
	starts := Connection{Owner: New(Dependencies{Slot: slot, Session: lastSession{last: last}, Tunnel: quietTunnel{state: client.TunnelState{Running: true, RuntimeGeneration: "r"}}})}
	if held := starts.State(); held != (capability.ConnectionState{Running: true, Runtime: "r", Session: last}) {
		t.Fatalf("%+v", held)
	}
	// Every event has its own signal of the supervision, and a closed one checks
	// nothing.
	signals := map[capability.ConnectionEvent]Signal{
		capability.ConnectionSuspended: Suspended, capability.ConnectionResumed: Resumed,
		capability.ConnectionChanging: Invalidated, capability.ConnectionStopping: Suppressed,
		capability.ConnectionClosed: Closed, capability.ConnectionAbandoned: Abandoned,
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
	if got.Status != capability.RecordUnknown || got.Code != "C" || *got.Attempt != (capability.ConnectionAttempt{RequestID: "a", OperationID: "b", Unknown: true}) ||
		*got.Evidence != (capability.ConnectionEvidence{RuntimeGeneration: "r", ComputerGeneration: 2, BuildID: "d"}) {
		t.Fatalf("%+v", got)
	}
	if none := silent(connector.RefusedUnknown); none.Status != capability.RecordUnknown || none.Code != "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" {
		t.Fatalf("%+v", none)
	}
}
