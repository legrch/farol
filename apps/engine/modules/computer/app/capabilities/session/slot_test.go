package session

import (
	"context"
	"errors"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func hostOf(runtime string) connector.Host {
	return connector.Host{
		Client:    identity.ChatGPT,
		RuntimeID: runtime,
	}
}

// The accessors return copies: changing a returned value never changes the
// slot.
func TestSlotAccessorsReturnCopies(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	host := slot.Host()
	host.RuntimeID = "changed"
	publication := slot.Publication()
	publication.Fence = "changed"
	attachment := slot.Attachment()
	attachment.name = "changed"
	if slot.Host().RuntimeID != "runtime" || slot.Publication().Fence != "1" || slot.Attachment().name != "first" {
		t.Fatal("an accessor exposed slot state")
	}
	if slot.transport != h.transport || slot.Closing() || slot.startupUncertain {
		t.Fatal("started slot", slot)
	}
	if slot.opened.Endpoint != (connector.Endpoint{
		Binding:    h.binding,
		SocketPath: "/fixture.sock",
		Token:      "token",
	}) {
		t.Fatal("opened endpoint")
	}
}

// Binding and Execution read exactly the fields Open's launch record never
// writes.
func TestSlotNarrowReadsKeepTheirValueAcrossTheLaunchRecord(t *testing.T) {
	h := newHarness(t)
	slot := h.service.install(slotSpec[parts]{
		Guard:      guardDouble{h.calls},
		Owner:      h.owner,
		Attachment: parts{"first"},
	})
	execution := identity.Execution{
		OwnerID:    "owner",
		TurnID:     "turn",
		Generation: "1",
	}
	slot.opened = connector.Opened{
		Endpoint:  h.transport.endpoint,
		Execution: execution,
	}
	file, digest := "launch.json", "digest"
	slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &file, &digest
	if slot.Binding() != h.binding || slot.Execution() != execution || *slot.opened.LaunchFile != "launch.json" {
		t.Fatal("narrow reads", slot.Binding(), slot.Execution())
	}
}

var _ capabilityport.Slot = SlotPort[parts]{}

// portHome answers from facts, which a test changes between calls, and records
// each question.
type portHome struct {
	facts map[string]bool
	asked []string
	capabilityport.SlotHome[parts]
}

func newPortHome() *portHome {
	h := &portHome{facts: map[string]bool{}}
	for _, name := range []string{"composed", "writes", "guarded", "joins", "routed", "issues"} {
		h.facts[name] = true
	}
	return h
}

func (h *portHome) answer(name string) bool {
	h.asked = append(h.asked, name)
	return h.facts[name]
}

func (h *portHome) Composed() bool {
	return h.answer("composed")
}

func (h *portHome) Writes() bool {
	return h.answer("writes")
}

func (h *portHome) Guarded(p parts) bool {
	return h.answer("guarded") && p.name == "first"
}

func (h *portHome) Joins(p parts) bool {
	return h.answer("joins") && p.name == "first"
}

func (h *portHome) Routed(p parts) bool {
	return h.answer("routed") && p.name == "first"
}

func (h *portHome) Issues(p parts) bool {
	return h.answer("issues") && p.name == "first"
}

func TestSlotPortKeepsSlotIdentity(t *testing.T) {
	first, second, home, other := &Slot[parts]{}, &Slot[parts]{}, newPortHome(), newPortHome()
	slotPort := PortOf(first, home)
	if slotPort != PortOf(first, home) || slotPort == PortOf(second, home) || slotPort == PortOf(first, other) {
		t.Fatal("slot identity changed")
	}
	if len(home.asked) != 0 {
		t.Fatal("asked before a method needed it", home.asked)
	}
}

func TestSlotPortWithoutASlotOrARootHasNoFacts(t *testing.T) {
	home := newPortHome()
	for _, slotPort := range []SlotPort[parts]{{}, PortOf(nil, home)} {
		if slotPort.Routed() || slotPort.Ready() {
			t.Fatal("no slot reported facts")
		}
	}
	if len(home.asked) != 0 {
		t.Fatal("asked without a slot", home.asked)
	}
	bare := PortOf[parts](&Slot[parts]{}, nil)
	if bare.Routed() || bare.Ready() {
		t.Fatal("a slot without a root is ready")
	}
}

// Each fact is read when a method is called, in order, and the first one that
// fails ends the reading.
func TestSlotPortReadsItsFactsInOrder(t *testing.T) {
	home := newPortHome()
	slotPort := PortOf(&Slot[parts]{
		host:       hostOf("runtime"),
		attachment: parts{"first"},
	}, home)
	for _, tc := range []struct {
		name string
		call func() bool
		all  []string
	}{
		{"routed", slotPort.Routed, []string{"composed", "routed", "issues"}},
		{"ready", slotPort.Ready, []string{"composed", "writes", "guarded", "joins", "routed", "issues"}},
	} {
		home.asked = nil
		if !tc.call() || !slices.Equal(home.asked, tc.all) {
			t.Fatal(tc.name, home.asked)
		}
		for i, lost := range tc.all {
			home.facts[lost], home.asked = false, nil
			if tc.call() || !slices.Equal(home.asked, tc.all[:i+1]) {
				t.Fatal(tc.name, "without", lost, home.asked)
			}
			home.facts[lost] = true
		}
	}
}

func TestSlotPortAsksItsRootOfItsOwnSlot(t *testing.T) {
	refused := errors.New("refused")
	host := hostOf("runtime")
	slot := &Slot[parts]{
		host:        host,
		publication: identity.Publication{Fence: "1"},
		attachment:  parts{"first"},
		opened: connector.Opened{
			Commands:  authority.WorkspaceCommands,
			Execution: identity.Execution{OwnerID: "owner"},
			Endpoint:  connector.Endpoint{Binding: identity.Binding{RuntimeID: "runtime"}},
		},
	}
	var kind authority.Capability = "read"
	home := &inspectedHome{
		t:       t,
		refused: refused,
		kind:    kind,
		host:    host,
	}
	slotPort := PortOf(slot, home)
	if slotPort.Host() != host || slotPort.Publication() != slot.publication || slotPort.Execution() != slot.opened.Execution ||
		slotPort.Binding() != slot.opened.Endpoint.Binding || slotPort.Sealed().OwnerID != "first" || slotPort.Commands() != authority.WorkspaceCommands {
		t.Fatal("another slot's facts")
	}
	if lease, err := slotPort.Admit(t.Context(), kind); lease != nil || err != refused {
		t.Fatal("admit", lease, err)
	}
	if err := slotPort.Current(t.Context(), func(current bool) error {
		if !current {
			t.Fatal("not current")
		}
		return refused
	}); err != refused {
		t.Fatal("current", err)
	}
}

func (g guardDouble) WithConnectorCurrent(_ context.Context, params capabilityport.WithConnectorCurrentParams) error {
	inspect := params.Inspect

	return inspect(true)
}

type backgroundStore struct {
	snapshot authority.Snapshot
}

func (s backgroundStore) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	return inspect(s.snapshot)
}

// A handle is the slot's identity: two slots of equal state are two handles,
// and a handle of a slot equals only itself.
func TestSlotHandleIsTheSlotsIdentity(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	var handle SlotHandle = slot
	if handle != SlotHandle(slot) || handle == SlotHandle(h.copyCurrent()) {
		t.Fatal("handle is not the slot's identity")
	}
	if handle.Binding() != slot.Binding() || handle.Execution() != slot.Execution() {
		t.Fatal("handle reads another slot")
	}
}

func TestSlotRefusesAnInvalidClient(t *testing.T) {
	home := newPortHome()
	for _, caller := range []identity.Client{"", "other"} {
		host := hostOf("runtime")
		host.Client = caller
		port := PortOf(&Slot[parts]{host: host}, home)
		if port.Ready() || port.Routed() || port.ConnectionID() != "" {
			t.Fatal("admitted an invalid client", caller)
		}
	}
}

type inspectedHome struct {
	capabilityport.SlotHome[parts]
	t       *testing.T
	refused error
	kind    authority.Capability
	host    connector.Host
}

func (*inspectedHome) Sealed(p parts) authority.Approval {
	return authority.Approval{OwnerID: p.name}
}

func (h *inspectedHome) Admit(_ context.Context, params capabilityport.AdmitParams[parts]) (capabilityport.Execution, error) {
	if params.Attachment.name != "first" || params.Kind != h.kind {
		h.t.Fatal("admitted", params.Attachment, params.Kind)
	}
	return nil, h.refused
}

func (h *inspectedHome) Current(_ context.Context, params capabilityport.CurrentParams[parts]) error {
	if params.Attachment.name != "first" || params.Host != h.host {
		h.t.Fatal("current of", params.Attachment, params.Host)
	}
	return params.Inspect(true)
}
