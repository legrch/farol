package session

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestCurrentStopBindingRefusesEveryIncompleteSlot(t *testing.T) {
	h := newHarness(t)
	query := func() error {
		_, err := h.service.CurrentStopBinding(context.Background())
		return err
	}
	if err := query(); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("no slot", err)
	}
	slot := h.service.install(slotSpec[parts]{
		Guard: guardDouble{h.calls},
		Owner: h.owner,
	})
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	if err := query(); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("uncertain startup", err)
	}
	slot.startupUncertain = false
	slot.opened = connector.Opened{}
	if err := query(); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("no runtime", err)
	}
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	out, err := h.service.CurrentStopBinding(context.Background())
	if err != nil || out != (capabilityport.StopConnectorBinding{
		BuildID:             h.binding.BuildID,
		BackendGeneration:   h.binding.BackendGeneration,
		RuntimeID:           h.binding.RuntimeID,
		ConnectorGeneration: h.binding.ConnectorGeneration,
	}) {
		t.Fatal("current binding", out, err)
	}
	h.service.current.closing = true
	if err := query(); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("closing", err)
	}
}

// slotBinding names one slot in the tests of the session's evidence.
var slotBinding = identity.Binding{
	BuildID:             "build",
	ProfileID:           "profile",
	BackendGeneration:   "backend",
	RuntimeID:           "runtime",
	ConnectorGeneration: "9007199254740993",
}

// The stop binding drops the profile and keeps every other identity field; the
// acknowledgement keeps its argument order. Each refuses with the session's
// refusal.
func TestStopsMapTheOriginalConnectorEvidence(t *testing.T) {
	h := newHarness(t)
	var stops capabilityport.StopConnectorEvidence = h.service
	slot := h.service.install(slotSpec[parts]{
		Guard: guardDouble{h.calls},
		Owner: h.owner,
	})
	slot.opened, slot.startupUncertain = connector.Opened{Endpoint: connector.Endpoint{Binding: slotBinding}}, false
	got, err := stops.CurrentStopBinding(context.Background())
	want := capabilityport.StopConnectorBinding{
		BuildID:             "build",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: slotBinding.ConnectorGeneration,
	}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	h.service.current, h.service.closed = nil, &closedSlot[parts]{binding: slotBinding}
	h.service.closedParentID, h.service.closedOperationID, h.service.closedDigest = "parent", "operation", "digest"
	if err := stops.VerifyOriginalClose(context.Background(), capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       "operation",
		ReceiptDigest:     "digest",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}); err != nil {
		t.Fatal(err)
	}
	h.service.closed = nil
	if got, err := stops.CurrentStopBinding(context.Background()); !refusal.Is(err, workspace.Unavailable()) || got != (capabilityport.StopConnectorBinding{}) {
		t.Fatal(got, err)
	}
	if err := stops.VerifyOriginalClose(context.Background(), capabilityport.OriginalClose{
		ParentID:          "parent",
		OperationID:       "operation",
		ReceiptDigest:     "digest",
		BackendGeneration: "backend",
		RuntimeID:         "runtime",
	}); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal(err)
	}
}
