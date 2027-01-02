package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

var docScope = Scope{
	ProfileID: "00000000-0000-4000-8000-00000000f00d",
	OwnerID:   "owner",
}

func slotEdit() *delivery.Pending {
	return &delivery.Pending{
		Backend:            delivery.Backend,
		OperationID:        "00000000-0000-4000-8000-000000000021",
		ProfileID:          docScope.ProfileID,
		WorkspaceID:        documentfixture.Folder,
		RelativePath:       "notes/today.md",
		ComputerGeneration: 4,
		BeforeSHA256:       strings.Repeat("8", 64),
		SubmittedAt:        documentfixture.Time,
	}
}

func TestTheSlotIsReplacedOverExactlyTheExpectedOne(t *testing.T) {
	d := documentfixture.Rich(t)
	empty, err := Project(d, docScope)
	if err != nil || empty.Pending != nil || empty.VerificationInvalidated || empty.Checked != documentfixture.Folder || empty.Revision != 10 {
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
	journal := slotEdit()
	journal.Backend = ""
	for _, other := range []*delivery.Pending{foreign, {ProfileID: docScope.ProfileID}, journal} {
		if _, ok := Replacement(d, docScope, empty, other, false); ok {
			t.Fatal("another profile, no generation or another journal")
		}
	}
}

func TestInvalidatingWithdrawsTheFolderProofAndMovesTheGeneration(t *testing.T) {
	d := documentfixture.Rich(t)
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
	if err != nil || !slot.VerificationInvalidated || slot.Checked != "" {
		t.Fatal(err)
	}
	// A check that failed leaves no mark, and is none that passed.
	failed, err := Project(next.With("setup.computer.reachable", "unreachable").With("setup.computer.outcomeUnknown", false), docScope)
	if err != nil || failed.VerificationInvalidated || failed.Checked != "" {
		t.Fatal(failed, err)
	}
}

func TestTheHistoricalJournalIsNeverAnEmptySlot(t *testing.T) {
	d := documentfixture.Rich(t)
	pending := object(t, `{"operationId":"o","workspaceId":"w","relativePath":"a","computerGeneration":1,"submittedAt":"2026-10-04T09:00:00Z"}`)
	for _, row := range []struct {
		d     *document.Object
		scope Scope
	}{{d.With("computer.pendingEdit", pending), docScope}, {d, Scope{ProfileID: "x"}}} {
		if _, err := Project(row.d, row.scope); !errors.Is(err, domain.ErrSettingsUnsupported) {
			t.Fatal(err)
		}
	}
}

// The delivery wire bounds a journal entry more tightly than the file does: an
// entry it cannot carry is never offered as a slot, nor written as one.
func TestTheSlotKeepsTheWireLimits(t *testing.T) {
	d := documentfixture.Rich(t)
	empty, err := Project(d, docScope)
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := Replacement(d, docScope, empty, slotEdit(), false)
	if !ok {
		t.Fatal("replacement")
	}
	for name, row := range map[string]struct {
		change func(*delivery.Pending)
		member string
		wire   bool
	}{
		"4096 bytes":           {func(p *delivery.Pending) { p.RelativePath = strings.Repeat("a", 4096) }, "relativePath", true},
		"multibyte over":       {func(p *delivery.Pending) { p.RelativePath = strings.Repeat("\u20ac", 1366) }, "relativePath", false},
		"unpaired surrogate":   {func(p *delivery.Pending) { p.RelativePath = "a\xed\xa0\x80" }, "relativePath", false},
		"nine fraction digits": {func(p *delivery.Pending) { p.SubmittedAt = "2026-10-04T09:00:00.123456789Z" }, "submittedAt", true},
		"ten fraction digits":  {func(p *delivery.Pending) { p.SubmittedAt = "2026-10-04T09:00:00.1234567890Z" }, "submittedAt", false},
		"the year nought":      {func(p *delivery.Pending) { p.SubmittedAt = "0000-01-01T00:00:00Z" }, "submittedAt", false},
		"no fraction":          {func(p *delivery.Pending) { p.SubmittedAt = "2026-10-04T09:00:00Z" }, "submittedAt", true},
	} {
		next := slotEdit()
		row.change(next)
		if _, ok := Replacement(d, docScope, empty, next, false); ok != row.wire {
			t.Error(name, "replacement", ok)
		}
		value := next.RelativePath
		if row.member == "submittedAt" {
			value = next.SubmittedAt
		}
		// The file itself still holds what an older writer saved there.
		held, err := document.Parse(saved.With("computer.pendingEdit."+row.member, value))
		if err != nil {
			t.Fatal(name, "the persisted reader", err)
		}
		if _, err := Project(held, docScope); (err == nil) != row.wire {
			t.Error(name, "projection", err)
		}
	}
	owner := docScope
	owner.OwnerID = "not an id"
	if _, err := Project(d, owner); !errors.Is(err, domain.ErrSettingsUnsupported) {
		t.Fatal("an owner the wire cannot carry", err)
	}
}
