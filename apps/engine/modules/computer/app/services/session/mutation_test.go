package session

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

var mutationExecution = connector.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}

func (a *leaveHook) Leave() {
	a.Admission.Leave()
	if a.after != nil {
		a.after()
	}
}

func (p *homeProbe) Composition() client.ConnectorComposition {
	enters, leaves := p.admission.Counts()
	p.held = append(p.held, enters-leaves)
	return p.ConnectorHome.Composition()
}

// openedWith installs a started slot that reports execution, as Open leaves it.
func (h *harness) openedWith(name string, execution connector.Execution) *Slot[parts] {
	h.t.Helper()
	slot := h.open(name)
	slot.opened.Execution = execution
	return slot
}

// Two slots of one confirmation are never mistaken, and no slot is none: a nil
// one does not become a handle.
func TestConfirmationNamesItsOwnSlot(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = client.ConnectorComposition{Write: true}
	slot := h.openedWith("first", mutationExecution)
	if err := (Confirmation[parts]{Sessions: h.service, Slot: slot}).Confirm(context.Background(), mutationExecution); err != nil {
		t.Fatal("exact slot refused", err)
	}
	for _, other := range []*Slot[parts]{nil, {}} {
		if err := (Confirmation[parts]{Sessions: h.service, Slot: other}).Confirm(context.Background(), mutationExecution); err == nil {
			t.Fatal("another slot was confirmed", other)
		}
	}
}
