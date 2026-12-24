package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
)

// TerminatedHandoffs acquires the terminated-retirement handoff claim of an
// inspection, returning the store's errors unchanged. Rules are the handoff
// store's canonical record rules.
type TerminatedHandoffs struct{ rules capability.HandoffRules }

// NewTerminatedHandoffs binds the record rules, so no composition can omit them.
func NewTerminatedHandoffs(rules capability.HandoffRules) TerminatedHandoffs {
	return TerminatedHandoffs{rules: rules}
}

var _ repo.TerminatedHandoffs = TerminatedHandoffs{}

// Handoff acquires the terminated-retirement handoff claim.
func (h TerminatedHandoffs) Handoff(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope) (repo.TerminatedHandoffClaim, error) {
	lease, err := handoffrepo.AcquireTerminatedRetirementInspection(ctx, handoffRoots(p, chat, h.rules), scope)
	if err != nil {
		return nil, err
	}
	return terminatedClaim{lease}, nil
}

type terminatedClaim struct{ *handoffrepo.ClosedLease }

func (c terminatedClaim) Observation() (repo.TerminatedHandoffObservation, error) {
	v, err := c.ClosedLease.Observation()
	return terminatedObservation(v), err
}

// terminatedObservation keeps every field of the store's observation the
// inspection joins; Steps counts the recorded stages.
func terminatedObservation(v handoffrepo.ClosedInspection) repo.TerminatedHandoffObservation {
	return repo.TerminatedHandoffObservation{Scope: v.Scope, ParentRoot: v.ParentRoot, ChatRoot: v.ChatRoot, HeadDigest: v.HeadDigest, HeadStage: v.HeadStage, Publication: v.Publication, NextBinding: v.NextBinding, AttemptID: v.AttemptID, Steps: len(v.Stages), Head: v.Head}
}
