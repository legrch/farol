package delivery

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Acknowledge clears the pending edit of a shown outcome.
func (d *Capability) Acknowledge(ctx context.Context, receipt capabilityport.FolderReceipt) error {
	if err := d.Ready(ctx); err != nil {
		return err
	}
	return proven(ctx, d.acknowledge(ctx, receipt))
}

// acknowledge accepts only the ID this lifetime gave the receipt of exactly this
// pending. It never initializes: a lifetime that offered nothing has no receipt.
func (d *Capability) acknowledge(ctx context.Context, shown capabilityport.FolderReceipt) error {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen || d.owner == nil {
		return errInvalid
	}
	receipt := d.receipts[shown.ID]
	if receipt == nil || receipt.Binding() != shown.Pending {
		return errInvalid
	}
	return d.owner.ack(ctx, receipt)
}

// ack validates pointer identity and exact still-current pending, then makes
// exactly one conditional clear. Known ACK is replayable without another save.
// ACK preserves the already confirmed verification invalidation.
// An uncertainty/memory-only warning may close UI delivery, but the effect and
// retirement stay fenced until the folder's next check. Unknown clear publication
// fences forever.
// A proven NotWritten receipt retains that refusal; it is not silently retried.
func (s *owner) ack(ctx context.Context, receipt *receipt) error {
	if receipt == nil {
		return errInvalid
	}
	a := s.attempts[receipt.pending.OperationID]
	if a == nil || a.receipt != receipt {
		return errInvalid
	}
	if receipt.attempted {
		return receipt.ackErr
	}
	if s.publicationFence {
		return errFenced
	}
	if s.retired {
		return errEffectUnsettled
	}
	if err := live(ctx); err != nil {
		return err
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return err
	}
	if !snapshot.Pending.Same(&a.binding) || a.uncertain && !snapshot.VerificationInvalidated {
		return errConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	receipt.attempted = true
	receipt.ackErr = s.save(ctx, snapshot, nil, false)
	receipt.acknowledged = receipt.ackErr == nil
	a.checkedAt = snapshot.Folders[a.binding.WorkspaceID]
	return receipt.ackErr
}
