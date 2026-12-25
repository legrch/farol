package recovery

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	handoffpolicy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

func TestHandoffRootsBindTheSelectedParentAndChat(t *testing.T) {
	roots := handoffRoots(recovery.RecoveryProfile{ProfileID: "p1", Root: "/p", Device: 1, Inode: 2}, recovery.RecoveryRoot{Path: "/p/chat", Device: 1, Inode: 4, OwnerUID: 501}, handoffpolicy.RecordValidator{})
	want := handoffrepo.Roots{Rules: handoffpolicy.RecordValidator{}, ProfileID: "p1", Parent: handoffrepo.Root{Path: "/p", Identity: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}}, Chat: handoffrepo.Root{Path: "/p/chat", Identity: journal.Root{Device: 1, Inode: 4, OwnerUID: 501}}}
	if roots != want {
		t.Fatalf("roots = %+v", roots)
	}
}

// A failed acquisition returns a nil claim, never a typed nil the service
// would close.
func TestJournalsReturnNoClaimOnFailure(t *testing.T) {
	absent := recovery.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := recovery.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	scope := journal.Scope{ProfileID: "p1", BackendGeneration: "g"}
	ctx := context.Background()
	for _, interrupted := range []bool{false, true} {
		if c, err := NewJournals(handoffpolicy.RecordValidator{}).Handoff(ctx, profile, absent, scope, interrupted); c != nil || err == nil {
			t.Fatalf("Handoff(%v) = %v, %v", interrupted, c, err)
		}
		if c, err := NewJournals(handoffpolicy.RecordValidator{}).Lifecycle(ctx, absent, scope, interrupted); c != nil || err == nil {
			t.Fatalf("Lifecycle(%v) = %v, %v", interrupted, c, err)
		}
	}
	if c, err := NewJournals(handoffpolicy.RecordValidator{}).Results(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Results = %v, %v", c, err)
	}
	if c, err := NewJournals(handoffpolicy.RecordValidator{}).Acknowledged(ctx, profile, absent, handoff.Binding{}, "h"); c != nil || err == nil {
		t.Fatalf("Acknowledged = %v, %v", c, err)
	}
	if v, err := NewJournals(handoffpolicy.RecordValidator{}).Inspect(ctx, absent); v != nil || err == nil {
		t.Fatalf("Inspect = %v, %v", v, err)
	}
}

// A failed preservation acquisition returns a nil claim, never a typed nil the
// service would close.
func TestPreservedJournalsReturnNoClaimOnFailure(t *testing.T) {
	absent := recovery.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := recovery.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	scope := journal.Scope{ProfileID: "p1", BackendGeneration: "g"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if c, err := NewPreservedJournals(handoffpolicy.RecordValidator{}).Handoff(ctx, profile, absent, scope); c != nil || err == nil {
		t.Fatalf("Handoff = %v, %v", c, err)
	}
	if c, err := NewPreservedJournals(handoffpolicy.RecordValidator{}).Lifecycle(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Lifecycle = %v, %v", c, err)
	}
	if c, err := NewPreservedJournals(handoffpolicy.RecordValidator{}).Results(ctx, absent, scope); c != nil || err == nil {
		t.Fatalf("Results = %v, %v", c, err)
	}
	if v, err := NewPreservedJournals(handoffpolicy.RecordValidator{}).Inspect(ctx, absent); v != nil || err == nil {
		t.Fatalf("Inspect = %v, %v", v, err)
	}
	// Without the original absolute budget nothing is acquired either.
	if c, err := NewPreservedJournals(handoffpolicy.RecordValidator{}).Handoff(context.Background(), profile, absent, scope); c != nil || err == nil {
		t.Fatalf("unbounded Handoff = %v, %v", c, err)
	}
}
