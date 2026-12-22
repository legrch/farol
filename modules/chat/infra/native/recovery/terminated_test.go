package recovery

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	handoffpolicy "github.com/legrch/farol/modules/chat/app/services/handoff"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
)

func TestTerminatedObservationKeepsEveryJoinedField(t *testing.T) {
	head := &port.HandoffHead{Digest: [32]byte{9}, EmptyRetirementChain: true}
	v := handoffrepo.ClosedInspection{Scope: port.JournalScope{ProfileID: "p", BackendGeneration: "g"}, ParentRoot: port.JournalRoot{Device: 1, Inode: 2, OwnerUID: 3}, ChatRoot: port.JournalRoot{Device: 1, Inode: 4, OwnerUID: 3},
		HeadDigest: [32]byte{9}, HeadStage: port.HandoffTerminated, Publication: port.HandoffPublication{HandoffID: "h"}, NextBinding: port.HandoffBinding{ProfileID: "next"}, AttemptID: "a",
		Stages: make([]handoffrepo.ClosedInspectionStage, 7), Head: head}
	want := port.TerminatedHandoffObservation{Scope: v.Scope, ParentRoot: v.ParentRoot, ChatRoot: v.ChatRoot, HeadDigest: v.HeadDigest, HeadStage: v.HeadStage, Publication: v.Publication, NextBinding: v.NextBinding, AttemptID: "a", Steps: 7, Head: head}
	if got := terminatedObservation(v); got != want {
		t.Fatalf("observation = %+v", got)
	}
}

// A failed acquisition returns a nil claim, never a typed nil the service
// would close.
func TestTerminatedHandoffsReturnNoClaimOnFailure(t *testing.T) {
	absent := port.RecoveryRoot{Path: filepath.Join(t.TempDir(), "absent"), ProfileID: "p1", Device: 1, Inode: 2, OwnerUID: 501, Mode: 0700}
	profile := port.RecoveryProfile{ProfileID: "p1", Root: filepath.Dir(absent.Path), Device: 1, Inode: 1}
	if c, err := (TerminatedHandoffs{Rules: handoffpolicy.RecordValidator{}}).Handoff(context.Background(), profile, absent, port.JournalScope{ProfileID: "p1", BackendGeneration: "g"}); c != nil || err == nil {
		t.Fatalf("Handoff = %v, %v", c, err)
	}
}
