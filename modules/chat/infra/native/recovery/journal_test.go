package recovery

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	handoffpolicy "github.com/legrch/farol/modules/chat/app/services/handoff"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
)

func TestHandoffRootsBindTheSelectedParentAndChat(t *testing.T) {
	roots := handoffRoots(port.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2}, port.RecoveryRoot{Path: "/p/chat", Device: 1, Inode: 4, OwnerUID: 501}, handoffpolicy.RecordValidator{})
	want := handoffrepo.Roots{Rules: handoffpolicy.RecordValidator{}, ProfileID: "p1", Parent: handoffrepo.Root{Path: "/p", Identity: port.JournalRoot{Device: 1, Inode: 2, OwnerUID: 501}}, Chat: handoffrepo.Root{Path: "/p/chat", Identity: port.JournalRoot{Device: 1, Inode: 4, OwnerUID: 501}}}
	if roots != want {
		t.Fatalf("roots = %+v", roots)
	}
}

// A failed acquisition returns a nil claim, never a typed nil the service
// would close.
func TestJournalsReturnNoClaimOnFailure(t *testing.T) {
	absent := port.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := port.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	scope := port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}
	ctx := context.Background()
	for _, interrupted := range []bool{false, true} {
		if c, err := (Journals{Rules: handoffpolicy.RecordValidator{}}).Handoff(ctx, profile, absent, scope, interrupted); c != nil || err == nil {
			t.Fatalf("Handoff(%v) = %v, %v", interrupted, c, err)
		}
		if c, err := (Journals{Rules: handoffpolicy.RecordValidator{}}).Lifecycle(ctx, absent, scope, interrupted); c != nil || err == nil {
			t.Fatalf("Lifecycle(%v) = %v, %v", interrupted, c, err)
		}
	}
	if c, err := (Journals{Rules: handoffpolicy.RecordValidator{}}).Results(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Results = %v, %v", c, err)
	}
	if c, err := (Journals{Rules: handoffpolicy.RecordValidator{}}).Acknowledged(ctx, profile, absent, port.HandoffBinding{}, "h"); c != nil || err == nil {
		t.Fatalf("Acknowledged = %v, %v", c, err)
	}
	if v, err := (Journals{Rules: handoffpolicy.RecordValidator{}}).Inspect(ctx, absent); v != nil || err == nil {
		t.Fatalf("Inspect = %v, %v", v, err)
	}
}

// A failed preservation acquisition returns a nil claim, never a typed nil the
// service would close.
func TestPreservedJournalsReturnNoClaimOnFailure(t *testing.T) {
	absent := port.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := port.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	scope := port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if c, err := (PreservedJournals{Rules: handoffpolicy.RecordValidator{}}).Handoff(ctx, profile, absent, scope); c != nil || err == nil {
		t.Fatalf("Handoff = %v, %v", c, err)
	}
	if c, err := (PreservedJournals{Rules: handoffpolicy.RecordValidator{}}).Lifecycle(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Lifecycle = %v, %v", c, err)
	}
	if c, err := (PreservedJournals{Rules: handoffpolicy.RecordValidator{}}).Results(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Results = %v, %v", c, err)
	}
	if v, err := (PreservedJournals{Rules: handoffpolicy.RecordValidator{}}).Inspect(ctx, absent); v != nil || err == nil {
		t.Fatalf("Inspect = %v, %v", v, err)
	}
	// Without the original absolute budget nothing is acquired either.
	if c, err := (PreservedJournals{Rules: handoffpolicy.RecordValidator{}}).Handoff(context.Background(), profile, absent, scope); c != nil || err == nil {
		t.Fatalf("unbounded Handoff = %v, %v", c, err)
	}
}
