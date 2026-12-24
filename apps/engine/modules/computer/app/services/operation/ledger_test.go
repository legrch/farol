package operation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestNewLedgerRequiresEveryPort(t *testing.T) {
	h := newHarness(t)
	ports := h.staging.ports()
	for name, d := range map[string]LedgerDependencies{
		"gate":    {Claims: h.claims, Staging: ports},
		"claims":  {Gate: h.gate, Staging: ports},
		"ready":   {Gate: h.gate, Claims: h.claims, Staging: Staging{Pending: ports.Pending, Parent: ports.Parent, Retire: ports.Retire}},
		"pending": {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Parent: ports.Parent, Retire: ports.Retire}},
		"parent":  {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Pending: ports.Pending, Retire: ports.Retire}},
		"retire":  {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Pending: ports.Pending, Parent: ports.Parent}},
	} {
		if l, err := NewLedger[*record](d); !errors.Is(err, ErrDependencies) || l != nil {
			t.Fatal(name, err)
		}
	}
}

// A key holding no record reads as Missing, never as the record's own entry.
func TestLedgerEntriesReadMissingRecords(t *testing.T) {
	h := newHarness(t)
	LedgerFixtureOf(h.ledger).Records()["missing"] = nil
	LedgerFixtureOf(h.ledger).Records()["pending"] = &record{pending: true, scratch: true}
	var missing, pending int
	h.gate.Lock()
	h.ledger.entries(func(e ledger.Entry) bool {
		if e.Missing {
			missing++
		} else if e.Phase == ledger.Pending && e.Scratch {
			pending++
		}
		return true
	})
	scratch := h.ledger.scratchPending()
	h.gate.Unlock()
	if missing != 1 || pending != 1 || !scratch {
		t.Fatal(missing, pending, scratch)
	}
}
