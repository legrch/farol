package recovery

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	handoffpolicy "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

func TestTerminatedObservationKeepsEveryJoinedField(t *testing.T) {
	head := &repo.HandoffHead{Digest: [32]byte{9}, EmptyRetirementChain: true}
	v := handoffrepo.ClosedInspection{Scope: journal.Scope{ProfileID: "p", BackendGeneration: "g"}, ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 3}, ChatRoot: journal.Root{Device: 1, Inode: 4, OwnerUID: 3},
		HeadDigest: [32]byte{9}, HeadStage: handoff.Terminated, Publication: handoff.Publication{HandoffID: "h"}, NextBinding: handoff.Binding{ProfileID: "next"}, AttemptID: "a",
		Stages: make([]handoffrepo.ClosedInspectionStage, 7), Head: head}
	want := repo.TerminatedHandoffObservation{Scope: v.Scope, ParentRoot: v.ParentRoot, ChatRoot: v.ChatRoot, HeadDigest: v.HeadDigest, HeadStage: v.HeadStage, Publication: v.Publication, NextBinding: v.NextBinding, AttemptID: "a", Steps: 7, Head: head}
	if got := terminatedObservation(v); got != want {
		t.Fatalf("observation = %+v", got)
	}
}

// A failed acquisition returns a nil claim, never a typed nil the service
// would close.
func TestTerminatedHandoffsReturnNoClaimOnFailure(t *testing.T) {
	absent := recovery.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := recovery.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	if c, err := NewTerminatedHandoffs(handoffpolicy.RecordValidator{}).Handoff(context.Background(), profile, absent, journal.Scope{ProfileID: "p1", BackendGeneration: "g"}); c != nil || err == nil {
		t.Fatalf("Handoff = %v, %v", c, err)
	}
}
