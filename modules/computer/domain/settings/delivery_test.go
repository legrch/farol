package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/document"
)

var docScope = Scope{ProfileID: "00000000-0000-4000-8000-00000000f00d", OwnerID: "owner"}

func slotEdit() *Pending {
	return &Pending{OperationID: "00000000-0000-4000-8000-000000000021", ProfileID: docScope.ProfileID, WorkspaceID: docFolder,
		RelativePath: "notes/today.md", ComputerGeneration: 4, BeforeSHA256: strings.Repeat("8", 64), SubmittedAt: docTime}
}

func TestTheSlotIsReplacedOverExactlyTheExpectedOne(t *testing.T) {
	d := rich(t)
	empty, err := Project(d, docScope)
	if err != nil || empty.Pending != nil || empty.Invalidated || empty.Revision != 10 {
		t.Fatal(err)
	}
	next, ok := Replacement(d, docScope, empty, slotEdit(), false)
	if !ok || next.Count("revision") != 11 || next.Get("setup.computer.verified") == nil {
		t.Fatal("replacement")
	}
	held, err := Project(next, docScope)
	if err != nil || held.Pending == nil || *held.Pending != *slotEdit() || held.Same(empty) || !held.Same(held) {
		t.Fatal(err)
	}
	if _, ok := Replacement(next, docScope, empty, nil, false); ok {
		t.Fatal("a stale expectation replaced the slot")
	}
	foreign := slotEdit()
	foreign.ProfileID = "00000000-0000-4000-8000-000000000abc"
	for _, other := range []*Pending{foreign, {ProfileID: docScope.ProfileID}} {
		if _, ok := Replacement(d, docScope, empty, other, false); ok {
			t.Fatal("another profile or no generation")
		}
	}
}

func TestInvalidatingWithdrawsTheFolderProofAndMovesTheGeneration(t *testing.T) {
	d := rich(t)
	empty, err := Project(d, docScope)
	if err != nil {
		t.Fatal(err)
	}
	next, ok := Replacement(d, docScope, empty, slotEdit(), true)
	if !ok || next.Get("setup.computer.verified") != nil || next.Count("computer.generation") != 5 ||
		next.Count("connectors.secureMcp.runtime.computerGeneration") != 5 || next.Get("connectors.secureMcp.attachment") != nil ||
		next.Get("nativeHosts.codex.agentVerification") == nil {
		t.Fatalf("%v %s", ok, document.Compact(next))
	}
	slot, err := Project(next, docScope)
	if err != nil || !slot.Invalidated {
		t.Fatal(err)
	}
}

func TestTheHistoricalJournalIsNeverAnEmptySlot(t *testing.T) {
	d := rich(t)
	pending := object(t, `{"operationId":"o","workspaceId":"w","relativePath":"a","computerGeneration":1,"submittedAt":"2026-10-04T09:00:00Z"}`)
	for _, row := range []struct {
		d     *document.Object
		scope Scope
	}{{d.With("computer.pendingEdit", pending), docScope}, {d, Scope{ProfileID: "x"}}} {
		if _, err := Project(row.d, row.scope); !errors.Is(err, Unsupported) {
			t.Fatal(err)
		}
	}
}
