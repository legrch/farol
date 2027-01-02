package stop

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Advance records exactly one next phase. Go independently validates the
// original Go connector Close ACK; TS lifecycle and Settings remain their own
// trusted effect owners. Neither equals-bytes nor a caller success boolean is
// an alternative proof of a lost original ACK.
func (o *Capability) Advance(
	ctx context.Context, params capabilityport.AdvanceParams) (journal.StopEntry, error) {
	parentID := params.ParentID
	phase := params.Phase
	closure := params.Closure
	plan := params.Plan
	settings := params.Saved
	cleanup := params.Cleanup

	if o == nil || o.store == nil || ctx == nil || ctx.Err() != nil {
		return journal.StopEntry{}, domain.ErrStopRefused
	}
	entry, err := o.store.ObserveOriginalStop(ctx, parentID)
	if err != nil {
		return journal.StopEntry{}, err
	}
	next := entry.Clone()
	next.Phase = phase
	switch phase {
	case journal.StopAcknowledged:
		if closure == nil || plan != nil || settings != nil || cleanup != nil || o.connector == nil ||
			o.connector.VerifyOriginalClose(ctx, capabilityport.OriginalClose{
				ParentID:          parentID,
				OperationID:       closure.ClosureOperationID,
				ReceiptDigest:     closure.ClosureDigest,
				BackendGeneration: closure.BackendGeneration,
				RuntimeID:         closure.RuntimeID,
			}) != nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
		next.Closure = closure
	case journal.StoppedSettingsIntent:
		if plan == nil || closure != nil || settings != nil || cleanup != nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
		next.SettingsIntent = plan
	case journal.StoppedSettingsAcknowledged:
		if settings == nil || closure != nil || plan != nil || cleanup != nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
		next.SettingsAck = settings
	case journal.StopCleanupIntent:
		if closure != nil || plan != nil || settings != nil || cleanup != nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
	case journal.StopComplete, journal.StopCleanupAcknowledged:
		// The desktop must produce a separate verified native directory
		// readback after cleanup. Independently recheck the original Go
		// connector closure, not a renderer boolean or a current idle status.
		if closure != nil || plan != nil || settings != nil ||
			entry.Closure == nil || o.connector == nil ||
			o.connector.VerifyOriginalClose(ctx, capabilityport.OriginalClose{
				ParentID:          parentID,
				OperationID:       entry.Closure.ClosureOperationID,
				ReceiptDigest:     entry.Closure.ClosureDigest,
				BackendGeneration: entry.Closure.BackendGeneration,
				RuntimeID:         entry.Closure.RuntimeID,
			}) != nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
		if phase == journal.StopCleanupAcknowledged {
			if cleanup == nil || cleanup.BackendGeneration != entry.Request.BackendGeneration ||
				cleanup.RuntimeID != entry.Request.RuntimeID {
				return journal.StopEntry{}, domain.ErrStopRefused
			}
			next.CleanupAck = cleanup
		} else if cleanup != nil || entry.CleanupAck == nil {
			return journal.StopEntry{}, domain.ErrStopRefused
		}
	default:
		return journal.StopEntry{}, domain.ErrStopRefused
	}
	if err = o.store.AdvanceStop(ctx, parentID, next); err != nil {
		return journal.StopEntry{}, err
	}
	return next, nil
}
