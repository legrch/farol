package command

import (
	"errors"
	"testing"
)

func TestReadyNeedsAReadableLedgerAndAJournal(t *testing.T) {
	h := newHarness(t)
	if !h.capability().Ready() {
		t.Fatal("a ledger with its journal is not ready")
	}
	for name, records := range map[string]*rootRecords{
		"refused": {view: h.l, err: errors.New("no view")},
		"no view": {},
	} {
		if rootOver(h, records).Ready() {
			t.Fatal(name, "ready over a ledger nobody can read")
		}
	}
	h.journal = nil
	var none *Capability
	if h.capability().Ready() || New(Deps{}).Ready() || none.Ready() {
		t.Fatal("ready without a journal or an owner")
	}
}
