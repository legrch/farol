package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
)

// limits bound every recovery lifecycle journal read.
var limits = lifecyclerepo.Limits{Bytes: 1048576, Records: 4096}

// Journals acquires the Chat journal claims of a recovery from the handoff,
// lifecycle and results stores, returning their errors unchanged. Rules are the
// handoff store's canonical record rules.
type Journals struct{ rules capability.HandoffRules }

// NewJournals binds the record rules, so no composition can omit them.
func NewJournals(rules capability.HandoffRules) Journals { return Journals{rules: rules} }

var _ repo.RecoveryJournals = Journals{}

// handoffRoots binds the selected parent and the Chat root of a handoff store.
func handoffRoots(p recovery.RecoveryProfile, chat recovery.RecoveryRoot, rules capability.HandoffRules) handoffrepo.Roots {
	if rules == nil {
		return handoffrepo.Roots{}
	}
	return handoffrepo.Roots{
		ProfileID: p.ProfileID,
		Parent:    handoffrepo.Root{Path: p.Root, Identity: journal.Root{Device: p.Device, Inode: p.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      handoffrepo.Root{Path: chat.Path, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}

func lifecycleRoot(chat recovery.RecoveryRoot) lifecyclerepo.Root {
	return lifecyclerepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
}

func resultsRoot(chat recovery.RecoveryRoot) result.Root {
	return result.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}
}

// Handoff acquires the closed, or the interrupted-retirement, handoff claim.
func (j Journals) Handoff(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope, interrupted bool) (repo.RecoveryHandoffClaim, error) {
	acquire := handoffrepo.AcquireClosedInspection
	if interrupted {
		acquire = handoffrepo.AcquireInterruptedRetirementInspection
	}
	lease, err := acquire(ctx, handoffRoots(p, chat, j.rules), scope)
	if err != nil {
		return nil, err
	}
	return handoffClaim{lease}, nil
}

// Lifecycle acquires the closed, or the interrupted-retirement, lifecycle claim.
func (Journals) Lifecycle(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope, interrupted bool) (repo.RecoveryLifecycleClaim, error) {
	acquire := lifecyclerepo.AcquireClosedInspection
	if interrupted {
		acquire = lifecyclerepo.AcquireInterruptedRetirementInspection
	}
	lease, err := acquire(ctx, lifecycleRoot(chat), scope, limits)
	if err != nil {
		return nil, err
	}
	return lifecycleClaim{lease}, nil
}

// Results acquires the closed results claim.
func (Journals) Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (repo.RecoveryResultsClaim, error) {
	lease, err := result.AcquireClosedInspection(ctx, resultsRoot(chat), scope)
	if err != nil {
		return nil, err
	}
	return resultsClaim{lease}, nil
}

// Acknowledged acquires the acknowledged handoff claim of handoffID.
func (j Journals) Acknowledged(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot, expected handoff.Binding, handoffID string) (repo.RecoveryAcknowledgedClaim, error) {
	lease, err := handoffrepo.AcquireAcknowledgedInspection(ctx, handoffRoots(p, chat, j.rules), expected, handoffID)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// Inspect reads the lifecycle snapshot with the existing read-only inspector.
func (Journals) Inspect(ctx context.Context, chat recovery.RecoveryRoot) (*recovery.LifecycleInspection, error) {
	life, err := lifecyclerepo.Inspect(ctx, lifecycleRoot(chat), limits)
	if err != nil || life == nil {
		return nil, err
	}
	v := &recovery.LifecycleInspection{Scope: life.Scope, Root: life.Root, SnapshotDigest: life.SnapshotDigest, Version: life.Version, WriteCount: life.WriteCount, TurnCount: life.TurnCount, PlanCount: life.PlanCount, Incarnations: life.Incarnations}
	if life.Retirement != nil {
		v.Retirement = &recovery.LifecycleRetirement{PreviousRevision: life.Retirement.PreviousRevision, Revision: life.Retirement.Revision, TurnCount: life.Retirement.TurnCount}
	}
	return v, nil
}

type handoffClaim struct{ *handoffrepo.ClosedLease }

func (c handoffClaim) Observation() (repo.RecoveryHandoffObservation, error) {
	v, err := c.ClosedLease.Observation()
	return repo.RecoveryHandoffObservation{Head: v.Head, Steps: len(v.Stages)}, err
}

type lifecycleClaim struct{ *lifecyclerepo.ClosedLease }

func (c lifecycleClaim) Observation() (repo.RecoveryLifecycleObservation, error) {
	v, err := c.ClosedLease.Observation()
	return repo.RecoveryLifecycleObservation{Scope: v.Scope, Root: v.Root, SnapshotDigest: v.SnapshotDigest, Revision: v.Revision, Incarnations: v.Incarnations, Retirement: v.Retirement}, err
}

type resultsClaim struct{ *result.ClosedLease }

func (c resultsClaim) Observation() (repo.RecoveryResultsObservation, error) {
	v, err := c.ClosedLease.Observation()
	return repo.RecoveryResultsObservation{Scope: v.Scope, Root: v.Root, StorageRoot: v.StorageRoot, ClaimDigest: v.ClaimDigest, ResultCount: v.ResultCount}, err
}

// PreservedJournals acquires the preservation claims of a preserved profile's
// original Chat journals, returning the stores' errors unchanged. Rules are the
// handoff store's canonical record rules.
type PreservedJournals struct{ rules capability.HandoffRules }

// NewPreservedJournals binds the record rules, so no composition can omit them.
func NewPreservedJournals(rules capability.HandoffRules) PreservedJournals {
	return PreservedJournals{rules: rules}
}

var _ repo.PreservedJournals = PreservedJournals{}

// Handoff acquires the handoff preservation claim.
func (j PreservedJournals) Handoff(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot, scope journal.Scope) (repo.PreservedHandoffClaim, error) {
	lease, err := handoffrepo.AcquirePreservationInspection(ctx, handoffRoots(p, chat, j.rules), scope)
	if err != nil {
		return nil, err
	}
	return preservedHandoff{lease}, nil
}

// Lifecycle acquires the lifecycle preservation claim.
func (PreservedJournals) Lifecycle(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (repo.PreservedLifecycleClaim, error) {
	lease, err := lifecyclerepo.AcquirePreservationInspection(ctx, lifecycleRoot(chat), scope, limits)
	if err != nil {
		return nil, err
	}
	return preservedLifecycle{lease}, nil
}

// Results acquires the results preservation claim.
func (PreservedJournals) Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (repo.PreservedResultsClaim, error) {
	lease, err := result.AcquirePreservationInspection(ctx, resultsRoot(chat), scope, result.TextLimits())
	if err != nil {
		return nil, err
	}
	return preservedResults{lease}, nil
}

// Inspect reads the lifecycle snapshot as Journals does.
func (PreservedJournals) Inspect(ctx context.Context, chat recovery.RecoveryRoot) (*recovery.LifecycleInspection, error) {
	return Journals{}.Inspect(ctx, chat)
}

type preservedHandoff struct{ *handoffrepo.PreservationLease }

func (c preservedHandoff) Observation() (recovery.PreservedHandoffObservation, error) {
	v, err := c.PreservationLease.Observation()
	return recovery.PreservedHandoffObservation{Scope: v.Scope, ParentRoot: v.ParentRoot, ChatRoot: v.ChatRoot, HeadDigest: v.HeadDigest, HeadStage: v.HeadStage, Steps: len(v.Stages), EmptyHead: v.EmptyHead}, err
}

type preservedLifecycle struct {
	*lifecyclerepo.PreservationLease
}

func (c preservedLifecycle) Observation() (*recovery.PreservedLifecycleObservation, error) {
	v, err := c.PreservationLease.Observation()
	if v == nil {
		return nil, err
	}
	o := &recovery.PreservedLifecycleObservation{Scope: v.Scope, Root: v.Root, SnapshotDigest: v.SnapshotDigest, WriteCount: v.WriteCount, TurnCount: v.TurnCount, PlanCount: v.PlanCount, Incarnations: v.Incarnations}
	if v.Retirement != nil {
		o.Retirement = &recovery.LifecycleRetirement{PreviousRevision: v.Retirement.PreviousRevision, Revision: v.Retirement.Revision, TurnCount: v.Retirement.TurnCount}
	}
	return o, err
}

type preservedResults struct{ *result.PreservationLease }

func (c preservedResults) Observation() (recovery.PreservedResultsObservation, error) {
	v, err := c.PreservationLease.Observation()
	return recovery.PreservedResultsObservation{Scope: v.Scope, Root: v.Root, StorageRoot: v.StorageRoot, ClaimDigest: v.ClaimDigest, SnapshotDigest: v.SnapshotDigest, ResultCount: v.ResultCount, Unresolved: v.Unresolved}, err
}
