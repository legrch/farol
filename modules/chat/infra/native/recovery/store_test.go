package recovery

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	handoffpolicy "github.com/legrch/farol/modules/chat/app/services/handoff"
)

// A failed store returns a nil owner, never a typed nil the service would
// close.
func TestStoresReturnNoOwnerOnFailure(t *testing.T) {
	absent := port.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	ctx := context.Background()
	if j, err := (Stores{Rules: handoffpolicy.RecordValidator{}}).Journal(ctx, absent); j != nil || err == nil {
		t.Fatalf("Journal = %v, %v", j, err)
	}
	if r, err := (Stores{Rules: handoffpolicy.RecordValidator{}}).Results(ctx, absent, port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}); r != nil || err == nil {
		t.Fatalf("Results = %v, %v", r, err)
	}
	if h, err := (Stores{Rules: handoffpolicy.RecordValidator{}}).Handoffs(ctx, port.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}, absent); h != nil || err == nil {
		t.Fatalf("Handoffs = %v, %v", h, err)
	}
	if a, b := (Stores{Rules: handoffpolicy.RecordValidator{}}).Gate(), (Stores{Rules: handoffpolicy.RecordValidator{}}).Gate(); a == nil || a == b {
		t.Fatal("each owner needs its own gate")
	}
}
