package access

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The owner's own start gives up the released entry; one that restricts stays,
// and the next lifetime reads no unfinished Stop.
func TestStopForgottenOnceTheOwnerConnected(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	admittedStop(t, f, 1)
	ledger := filepath.Join(f.root, stopLedgerName)
	before, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	f.store = restored(t, f)
	if err := f.store.ForgetReleasedStop(ctx); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(ledger); err != nil || !bytes.Equal(before, after) {
		t.Fatal("an entry that restricts was given up", err)
	}
	if held, err := f.store.SettleInheritedStop(ctx, true); err != nil || held {
		t.Fatal(held, err)
	}
	for range 2 {
		if err := f.store.ForgetReleasedStop(ctx); err != nil {
			t.Fatal(err)
		}
	}
	next := restored(t, f)
	s, err := next.StopStatus(ctx)
	if err != nil || s.Restricted || s.Ledger.Unfinished() || len(s.Ledger.Entries) != 0 {
		t.Fatal(s.Ledger.Entries, err)
	}
	if _, err := next.Status(ctx); err != nil {
		t.Fatal(err)
	}
	f.store = next
	admittedStop(t, f, 2)
}
