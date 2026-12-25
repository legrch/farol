package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	start "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

type tunnel struct {
	capability.StartTunnel
	state client.TunnelState
}

type held struct {
	capability.StartSession
	last connector.Session
}

func (h held) Last() connector.Session { return h.last }

func (t tunnel) State() client.TunnelState { return t.state }

func TestTheStartsOwnerIsAskedAndItsAnswerIsWhole(t *testing.T) {
	ctx := context.Background()
	// The task under way is another's, so no signal looks further.
	slot := new(admission.Slot)
	if _, free := slot.Claim(); !free {
		t.Fatal("a new slot is held")
	}
	last := connector.Session{Binding: connector.Binding{RuntimeID: "r"}, Open: true}
	starts := Starts{Owner: start.New(start.Dependencies{Slot: slot, Session: held{last: last}, Tunnel: tunnel{state: client.TunnelState{Running: true, RuntimeGeneration: "r"}}})}
	if held := starts.State(); held != (capability.ConnectionState{Running: true, Runtime: "r", Session: last}) {
		t.Fatalf("%+v", held)
	}
	// Every event has a signal of the supervision, and a closed one checks nothing.
	for event := capability.ConnectionSuspended; event <= capability.ConnectionAbandoned; event++ {
		if events[event] == 0 && event != capability.ConnectionSuspended {
			t.Fatal("no signal for", event)
		}
		starts.Signal(ctx, event)
	}
	if reports := starts.Observe(ctx); len(reports) != 0 {
		t.Fatal(reports)
	}
	got := answered(start.Outcome{Status: start.Unknown, Code: "C", Attempt: &start.Attempt{RequestID: "a", OperationID: "b", Unknown: true},
		Evidence: &start.Evidence{RuntimeGeneration: "r", ComputerGeneration: 2, BuildID: "d"}})
	if got.Status != capability.RecordUnknown || got.Code != "C" || *got.Attempt != (capability.ConnectionAttempt{RequestID: "a", OperationID: "b", Unknown: true}) ||
		*got.Evidence != (capability.ConnectionEvidence{RuntimeGeneration: "r", ComputerGeneration: 2, BuildID: "d"}) {
		t.Fatalf("%+v", got)
	}
	if none := lost(connector.RefusedUnknown); none.Status != capability.RecordUnknown || none.Code != "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" {
		t.Fatalf("%+v", none)
	}
}
