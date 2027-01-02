package publication

import (
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestKnownFenceIsAbsentWithoutARecord(t *testing.T) {
	var absent *Known
	if fence, published := absent.Fence(); published || fence != "" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{Publication: identity.Publication{Fence: "7"}}).Fence(); !published || fence != "7" {
		t.Fatal(fence, published)
	}
	if fence, published := (&Known{}).Fence(); !published || fence != "" {
		t.Fatal("a record without a fence is still a record", fence, published)
	}
}

// The selection is read through a record that may not exist.
func TestCarriedIsTheRecordsSelection(t *testing.T) {
	var absent *Known
	task := &struct {
		name string
	}{"task"}
	if absent.Carried() != nil || (&Known{}).Carried() != nil || (&Known{Task: task}).Carried() != any(task) {
		t.Fatal("selection crossed", absent.Carried())
	}
}

// A copy shares the selection and no approval, and there is none without a record.
func TestCloneSharesOnlyTheSelection(t *testing.T) {
	var absent *Known
	if absent.Clone() != nil || !absent.Expiry().IsZero() {
		t.Fatal("an absent record was copied")
	}
	current := authority.Approval{Capabilities: []authority.Capability{authority.List}}
	known := &Known{
		Approval: current.Clone(),
		Current:  &current,
		Task: &struct {
			name string
		}{"task"},
	}
	copied := known.Clone()
	copied.Approval.Capabilities[0], copied.Current.Capabilities[0] = authority.Write, authority.Write
	if copied == known || copied.Current == known.Current || copied.Task != known.Task ||
		known.Approval.Capabilities[0] != authority.List || known.Current.Capabilities[0] != authority.List {
		t.Fatal("copied", copied)
	}
}

func TestARenewalIsCountedAndKeepsItsOwnApproval(t *testing.T) {
	renewed := authority.Approval{
		Generation:   2,
		Capabilities: []authority.Capability{authority.List},
	}
	known := &Known{Approval: authority.Approval{Generation: 1}}
	if !known.Renewed(renewed) || known.RefreshCount != 1 || known.Current.Generation != 2 || known.Approval.Generation != 1 {
		t.Fatal(known)
	}
	if renewed.Capabilities[0] = authority.Write; known.Current.Capabilities[0] != authority.List {
		t.Fatal("shared", known.Current)
	}
	full := &Known{RefreshCount: math.MaxUint64}
	if full.Renewed(renewed) || full.Current != nil || full.RefreshCount != math.MaxUint64 {
		t.Fatal("wrapped", full)
	}
}

// A receipt matches only the record in force at its own fence, on a known root.
func TestMatchesOnlyTheReceiptInForce(t *testing.T) {
	receipt := identity.Publication{Fence: "1"}
	in := Current{
		Revision: 1,
		Known:    &Known{Publication: receipt},
	}
	if !in.Matches(receipt) || in.Matches(identity.Publication{Fence: "2"}) {
		t.Fatal("receipt")
	}
	for name, edit := range map[string]func(*Current){
		"unknown":     func(c *Current) { c.Unknown = true },
		"exhausted":   func(c *Current) { c.Exhausted = true },
		"withdrawing": func(c *Current) { c.Withdrawing = true },
		"fence":       func(c *Current) { c.Revision = 2 },
		"no record":   func(c *Current) { c.Known = nil },
	} {
		held := in
		edit(&held)
		if held.Matches(receipt) {
			t.Error(name)
		}
	}
}
