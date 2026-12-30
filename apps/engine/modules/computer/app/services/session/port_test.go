package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

var _ capability.Slot = SlotPort[parts]{}

// portHome answers from facts, which a test changes between calls, and records
// each question.
type portHome struct {
	facts map[string]bool
	asked []string
	SlotHome[parts]
}

func newPortHome() *portHome {
	h := &portHome{facts: map[string]bool{}}
	for _, name := range []string{"composed", "writes", "guarded", "joins", "routed", "issues"} {
		h.facts[name] = true
	}
	answer := func(name string) bool {
		h.asked = append(h.asked, name)
		return h.facts[name]
	}
	of := func(name string) func(parts) bool {
		return func(p parts) bool { return answer(name) && p.name == "first" }
	}
	h.SlotHome = SlotHome[parts]{
		Composed: func() bool { return answer("composed") }, Writes: func() bool { return answer("writes") },
		Guarded: of("guarded"), Joins: of("joins"), Routed: of("routed"), Issues: of("issues"),
	}
	return h
}

func TestSlotPortKeepsSlotIdentity(t *testing.T) {
	first, second, home, other := &Slot[parts]{}, &Slot[parts]{}, newPortHome(), newPortHome()
	port := PortOf(first, &home.SlotHome)
	if port != PortOf(first, &home.SlotHome) || port == PortOf(second, &home.SlotHome) || port == PortOf(first, &other.SlotHome) {
		t.Fatal("slot identity changed")
	}
	if len(home.asked) != 0 {
		t.Fatal("asked before a method needed it", home.asked)
	}
}

func TestSlotPortWithoutASlotOrARootHasNoFacts(t *testing.T) {
	home := newPortHome()
	for _, port := range []SlotPort[parts]{{}, PortOf(nil, &home.SlotHome)} {
		if port.Present() || port.Guarded() || port.Attached() || port.Routed() || port.Ready() {
			t.Fatal("no slot reported facts")
		}
	}
	if len(home.asked) != 0 {
		t.Fatal("asked without a slot", home.asked)
	}
	bare := PortOf[parts](&Slot[parts]{}, nil)
	if !bare.Present() || bare.Guarded() || bare.Attached() || bare.Routed() || bare.Ready() {
		t.Fatal("a slot without a root is ready")
	}
}

// Each fact is read when a method is called, in order, and the first one that
// fails ends the reading.
func TestSlotPortReadsItsFactsInOrder(t *testing.T) {
	home := newPortHome()
	port := PortOf(&Slot[parts]{attachment: parts{"first"}}, &home.SlotHome)
	for _, tc := range []struct {
		name string
		call func() bool
		all  []string
	}{
		{"guarded", port.Guarded, []string{"guarded"}},
		{"attached", port.Attached, []string{"routed"}},
		{"routed", port.Routed, []string{"composed", "routed", "issues"}},
		{"ready", port.Ready, []string{"composed", "writes", "guarded", "joins", "routed", "issues"}},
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
	slot := &Slot[parts]{host: host, publication: wire.Publication{Fence: "1"}, attachment: parts{"first"},
		opened: connector.Opened{Commands: authority.WorkspaceCommands, Execution: wire.Execution{OwnerID: "owner"}, Endpoint: connector.Endpoint{Binding: wire.Binding{RuntimeID: "runtime"}}}}
	var kind authority.Capability = "read"
	home := &SlotHome[parts]{
		Sealed: func(p parts) authority.Approval { return authority.Approval{OwnerID: p.name} },
		Admit: func(_ context.Context, p parts, got authority.Capability) (capability.Execution, error) {
			if p.name != "first" || got != kind {
				t.Fatal("admitted", p, got)
			}
			return nil, refused
		},
		Current: func(_ context.Context, p parts, got connector.Host, inspect func(bool) error) error {
			if p.name != "first" || got != host {
				t.Fatal("current of", p, got)
			}
			return inspect(true)
		},
	}
	port := PortOf(slot, home)
	if port.Host() != host || port.Publication() != slot.publication || port.Execution() != slot.opened.Execution ||
		port.Binding() != slot.opened.Endpoint.Binding || port.Sealed().OwnerID != "first" || port.Commands() != authority.WorkspaceCommands {
		t.Fatal("another slot's facts")
	}
	if lease, err := port.Admit(t.Context(), kind); lease != nil || err != refused {
		t.Fatal("admit", lease, err)
	}
	if err := port.Current(t.Context(), func(current bool) error {
		if !current {
			t.Fatal("not current")
		}
		return refused
	}); err != refused {
		t.Fatal("current", err)
	}
}

func (g guardDouble) WithConnectorCurrent(_ context.Context, _ connector.Host, inspect func(bool) error) error {
	return inspect(true)
}

type backgroundStore struct{ snapshot port.AccessSnapshot }

func (s backgroundStore) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	return inspect(s.snapshot)
}

func TestRunningChecksTheOriginalCeilingAndFixedDeadline(t *testing.T) {
	h := newHarness(t)
	approval := h.ports.approval.Clone()
	approval.Commands = authority.FullCommands
	participant := authority.Participant{ParticipantID: "participant"}
	participant.Grant.Commands = authority.FullCommands
	host := connector.Host{ProfileID: "profile", ConnectorGeneration: 7}
	slot := &Slot[parts]{host: host}
	ceiling := connector.ExecutionCeiling{Participant: participant, Approval: approval}
	b, err := h.service.join(slot, ceiling, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.journal = backgroundStore{port.AccessSnapshot{Participant: &participant, Approval: &approval}}
	r := running{owner: b, binding: authority.Binding{ParticipantID: "participant"}, deadline: h.clock.Now().Add(time.Minute)}
	check := func(want bool) {
		t.Helper()
		calls := 0
		err := r.WithSnapshot(t.Context(), "participant", func(v port.AccessSnapshot) error {
			calls++
			if !v.Participant.Grant.ExpiresAt.Equal(r.Deadline()) {
				t.Fatal("renewed command")
			}
			return nil
		})
		if (err == nil) != want || (calls == 1) != want {
			t.Fatal(want, calls, err)
		}
	}
	check(true)
	approval.Commands = authority.NoCommands
	check(false)
	approval.Commands = authority.FullCommands
	participant.Grant.AuthorityID = "different"
	check(false)
	participant.Grant.AuthorityID = ""
	approval.ExpiresAt = approval.ExpiresAt.Add(time.Hour)
	check(true)
	h.clock.now = r.deadline
	check(false)
	slot.host.ConnectorGeneration++
	if _, err := h.service.join(slot, ceiling, b); err == nil {
		t.Fatal("joined different configuration")
	}
}
