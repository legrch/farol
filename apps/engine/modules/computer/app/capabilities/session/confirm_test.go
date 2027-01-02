package session

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/refusal"
)

// leaveHook is an Admission whose Leave runs after the admission is released,
// as another holder would. A read of slot state after Leave sees what it did.
type leaveHook struct {
	*fake.Admission
	after func()
}

// homeProbe reports the held admissions at the composition read.
type homeProbe struct {
	clientport.ConnectorHome
	admission *fake.Admission
	held      []int
}

func TestConfirmMutationSlotConfirmsOnlyTheExactLiveSlot(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	slot := h.openedWith("first", mutationExecution)
	confirm := func(handle SlotHandle, execution identity.Execution) error {
		return h.service.confirmMutationSlot(context.Background(), handle, execution)
	}
	if err := confirm(slot, mutationExecution); err != nil {
		t.Fatal("exact slot refused", err)
	}
	var typedNil *Slot[parts]
	for name, arrange := range map[string]func() (SlotHandle, identity.Execution){
		"no handle":                   func() (SlotHandle, identity.Execution) { return nil, mutationExecution },
		"typed nil handle":            func() (SlotHandle, identity.Execution) { return typedNil, mutationExecution },
		"other slot with equal state": func() (SlotHandle, identity.Execution) { return h.copyCurrent(), mutationExecution },
		"owner":                       func() (SlotHandle, identity.Execution) { e := mutationExecution; e.OwnerID = "other"; return slot, e },
		"session": func() (SlotHandle, identity.Execution) {
			e := mutationExecution
			e.SessionID = "other"
			return slot, e
		},
		"task":       func() (SlotHandle, identity.Execution) { e := mutationExecution; e.TaskID = "other"; return slot, e },
		"task epoch": func() (SlotHandle, identity.Execution) { e := mutationExecution; e.TaskEpoch = "2"; return slot, e },
		"participant": func() (SlotHandle, identity.Execution) {
			e := mutationExecution
			e.ParticipantID = "other"
			return slot, e
		},
		"turn":       func() (SlotHandle, identity.Execution) { e := mutationExecution; e.TurnID = "other"; return slot, e },
		"generation": func() (SlotHandle, identity.Execution) { e := mutationExecution; e.Generation = "2"; return slot, e },
	} {
		handle, execution := arrange()
		if err := confirm(handle, execution); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(name, "confirmed", err)
		}
	}
	if err := confirm(slot, mutationExecution); err != nil || h.service.current != slot {
		t.Fatal("a refusal changed the slot", err)
	}
}

func TestConfirmMutationSlotRefusesAnUnusableSlot(t *testing.T) {
	for name, arrange := range map[string]func(*harness, *Slot[parts]){
		"closing":           func(h *harness, _ *Slot[parts]) { h.service.current.closing = true },
		"startup uncertain": func(h *harness, _ *Slot[parts]) { h.service.current.startupUncertain = true },
		"no current slot":   func(h *harness, _ *Slot[parts]) { h.service.current = nil },
		"no write owner":    func(h *harness, _ *Slot[parts]) { h.ports.composition = clientport.ConnectorComposition{} },
		"foreign write owner": func(h *harness, _ *Slot[parts]) {
			h.ports.composition = clientport.ConnectorComposition{
				Write:   true,
				Foreign: true,
			}
		},
	} {
		h := newHarness(t)
		h.ports.composition = clientport.ConnectorComposition{Write: true}
		slot := h.openedWith("first", mutationExecution)
		arrange(h, slot)
		if err := h.service.confirmMutationSlot(context.Background(), slot, mutationExecution); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(name, "confirmed", err)
		}
	}
}

// NF-1512-SCOPE: after Close and Open a request that names the closed slot is
// refused even when its binding and execution equal the new slot's.
func TestConfirmMutationSlotRefusesTheClosedSlotAfterReopen(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	old := h.openedWith("first", mutationExecution)
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := h.openedWith("second", mutationExecution)
	if old.Binding() != current.Binding() || old.Execution() != current.Execution() {
		t.Fatal("fixture slots differ in more than identity")
	}
	if err := h.service.confirmMutationSlot(context.Background(), old, mutationExecution); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("the closed slot was confirmed", err)
	}
	if err := h.service.confirmMutationSlot(context.Background(), current, mutationExecution); err != nil {
		t.Fatal("the new slot was refused", err)
	}
	h.service.current = nil
	if err := h.service.confirmMutationSlot(context.Background(), (*Slot[parts])(nil), mutationExecution); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("a typed nil handle matched the absent current slot", err)
	}
}

// The comparison and the composition read happen under the one admission,
// which is released on return, whatever the answer.
func TestConfirmMutationSlotComparesUnderTheAdmission(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	probe := &homeProbe{
		ConnectorHome: h.ports,
		admission:     h.admission,
	}
	hook := &leaveHook{Admission: h.admission}
	d := h.dependencies(h.lifetime, func() {})
	d.Home, d.Admission = probe, hook
	service, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	slot := service.install(slotSpec[parts]{
		Guard:      guardDouble{h.calls},
		Owner:      h.owner,
		Attachment: parts{"first"},
	})
	slot.opened = connector.Opened{
		Endpoint:  h.transport.endpoint,
		Execution: mutationExecution,
	}
	slot.startupUncertain = false
	// Another holder closes the slot the moment the admission is released: a
	// comparison made after Leave would see it.
	hook.after = func() { slot.closing = true }
	if err := service.confirmMutationSlot(context.Background(), slot, mutationExecution); err != nil {
		t.Fatal("compared after the admission was released", err)
	}
	if len(probe.held) != 1 || probe.held[0] != 1 {
		t.Fatal("composition read outside the admission", probe.held)
	}
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("admission not taken and released once", enters, leaves)
	}
	if err := service.confirmMutationSlot(context.Background(), slot, mutationExecution); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("closing slot confirmed", err)
	}
	if enters, leaves := h.admission.Counts(); enters != 2 || leaves != 2 {
		t.Fatal("refusal did not release the admission", enters, leaves)
	}
}

func TestConfirmMutationSlotWaitsForTheAdmissionAndRefusesEndedContexts(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	slot := h.openedWith("first", mutationExecution)
	confirm := func(ctx context.Context) error { return h.service.confirmMutationSlot(ctx, slot, mutationExecution) }
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var nilContext context.Context
	for name, ctx := range map[string]context.Context{
		"cancelled": ended,
		"nil":       nilContext,
	} {
		if err := confirm(ctx); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(name, "context admitted", err)
		}
	}
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("an ended context took the admission", enters, leaves) // only the harness's own open
	}
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		err := confirm(waiting)
		done <- err
	}()
	bound, release := context.WithTimeout(context.Background(), wait)
	defer release()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("did not wait for the held admission", err)
	}
	stop()
	if err := <-done; !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("cancelled waiter", err)
	}
	h.admission.Release()
	if err := confirm(context.Background()); err != nil {
		t.Fatal("refused after release", err)
	}
}

var mutationExecution = identity.Execution{
	OwnerID:       "owner",
	SessionID:     "session",
	TaskID:        "task",
	TaskEpoch:     "1",
	ParticipantID: "participant",
	TurnID:        "turn",
	Generation:    "1",
}

func (a *leaveHook) Leave() {
	a.Admission.Leave()
	if a.after != nil {
		a.after()
	}
}

func (p *homeProbe) Composition() clientport.ConnectorComposition {
	enters, leaves := p.admission.Counts()
	p.held = append(p.held, enters-leaves)
	return p.ConnectorHome.Composition()
}

// openedWith installs a started slot that reports execution, as Open leaves it.
func (h *harness) openedWith(name string, execution identity.Execution) *Slot[parts] {
	h.t.Helper()
	slot := h.open(name)
	slot.opened.Execution = execution
	return slot
}

// Two slots of one confirmation are never mistaken, and no slot is none: a nil
// one does not become a handle.
func TestConfirmationNamesItsOwnSlot(t *testing.T) {
	h := newHarness(t)
	h.ports.composition = clientport.ConnectorComposition{Write: true}
	slot := h.openedWith("first", mutationExecution)
	if err := (Confirmation[parts]{
		Sessions: h.service,
		Slot:     slot,
	}).Confirm(context.Background(), mutationExecution); err != nil {
		t.Fatal("exact slot refused", err)
	}
	for _, other := range []*Slot[parts]{nil, {}} {
		if err := (Confirmation[parts]{
			Sessions: h.service,
			Slot:     other,
		}).Confirm(context.Background(), mutationExecution); err == nil {
			t.Fatal("another slot was confirmed", other)
		}
	}
}
