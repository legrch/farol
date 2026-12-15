package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/results"
)

// limits bound every recovery lifecycle journal read.
var limits = lifecyclerepo.Limits{Bytes: 1048576, Records: 4096}

// Journals acquires the Chat journal claims of a recovery from the handoff,
// lifecycle and results stores, returning their errors unchanged.
type Journals struct{}

var _ port.RecoveryJournals = Journals{}

// handoffRoots binds the selected parent and the Chat root of a handoff store.
func handoffRoots(p port.RecoveryProfile, chat port.RecoveryRoot) handoffrepo.Roots {
	return handoffrepo.Roots{
		ProfileID: p.ProfileID,
		Parent:    handoffrepo.Root{Path: p.Root, Identity: port.JournalRoot{Device: p.Device, Inode: p.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      handoffrepo.Root{Path: chat.Path, Identity: port.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}

func lifecycleRoot(chat port.RecoveryRoot) lifecyclerepo.Root {
	return lifecyclerepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
}

func resultsRoot(chat port.RecoveryRoot) results.Root {
	return results.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: port.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}
}

// Handoff acquires the closed, or the interrupted-retirement, handoff claim.
func (Journals) Handoff(ctx context.Context, p port.RecoveryProfile, chat port.RecoveryRoot, scope port.JournalScope, interrupted bool) (port.RecoveryHandoffClaim, error) {
	acquire := handoffrepo.AcquireClosedInspection
	if interrupted {
		acquire = handoffrepo.AcquireInterruptedRetirementInspection
	}
	lease, err := acquire(ctx, handoffRoots(p, chat), scope)
	if err != nil {
		return nil, err
	}
	return handoffClaim{lease}, nil
}

// Lifecycle acquires the closed, or the interrupted-retirement, lifecycle claim.
func (Journals) Lifecycle(ctx context.Context, chat port.RecoveryRoot, scope port.JournalScope, interrupted bool) (port.RecoveryLifecycleClaim, error) {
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
func (Journals) Results(ctx context.Context, chat port.RecoveryRoot, scope port.JournalScope) (port.RecoveryResultsClaim, error) {
	lease, err := results.AcquireClosedInspection(ctx, resultsRoot(chat), scope)
	if err != nil {
		return nil, err
	}
	return resultsClaim{lease}, nil
}

// Acknowledged acquires the acknowledged handoff claim of handoffID.
func (Journals) Acknowledged(ctx context.Context, p port.RecoveryProfile, chat port.RecoveryRoot, expected port.HandoffBinding, handoffID string) (port.RecoveryAcknowledgedClaim, error) {
	lease, err := handoffrepo.AcquireAcknowledgedInspection(ctx, handoffRoots(p, chat), expected, handoffID)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// Inspect reads the lifecycle snapshot with the existing read-only inspector.
func (Journals) Inspect(ctx context.Context, chat port.RecoveryRoot) (*port.RecoveryLifecycleInspection, error) {
	life, err := lifecyclerepo.Inspect(ctx, lifecycleRoot(chat), limits)
	if err != nil || life == nil {
		return nil, err
	}
	v := &port.RecoveryLifecycleInspection{Scope: life.Scope, Root: life.Root, SnapshotDigest: life.SnapshotDigest, WriteCount: life.WriteCount, TurnCount: life.TurnCount, Incarnations: life.Incarnations}
	if life.Retirement != nil {
		v.Retirement = &port.RecoveryLifecycleRetirement{PreviousRevision: life.Retirement.PreviousRevision, Revision: life.Retirement.Revision, TurnCount: life.Retirement.TurnCount}
	}
	return v, nil
}

type handoffClaim struct{ *handoffrepo.ClosedLease }

func (c handoffClaim) Observation() (port.RecoveryHandoffObservation, error) {
	v, err := c.ClosedLease.Observation()
	return port.RecoveryHandoffObservation{Head: v.Head, Steps: len(v.Stages)}, err
}

type lifecycleClaim struct{ *lifecyclerepo.ClosedLease }

func (c lifecycleClaim) Observation() (port.RecoveryLifecycleObservation, error) {
	v, err := c.ClosedLease.Observation()
	return port.RecoveryLifecycleObservation{Scope: v.Scope, Root: v.Root, SnapshotDigest: v.SnapshotDigest, Incarnations: v.Incarnations, Retirement: v.Retirement}, err
}

type resultsClaim struct{ *results.ClosedLease }

func (c resultsClaim) Observation() (port.RecoveryResultsObservation, error) {
	v, err := c.ClosedLease.Observation()
	return port.RecoveryResultsObservation{Scope: v.Scope, Root: v.Root, StorageRoot: v.StorageRoot, ClaimDigest: v.ClaimDigest, ResultCount: v.ResultCount}, err
}
