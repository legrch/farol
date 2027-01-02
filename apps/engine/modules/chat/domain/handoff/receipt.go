package handoff

import (
	"math"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (b Binding) Valid() bool {
	return opaque.Valid(b.ProfileID) && opaque.Valid(b.BackendGeneration) && opaque.Valid(b.BuildID) && opaque.Valid(b.HostLifetimeID) && opaque.Valid(b.ChildLaunchID) && b.ParentRoot.Valid() && b.ChatRoot.Valid() && b.ParentRoot.OwnerUID == b.ChatRoot.OwnerUID && b.ParentRoot.Device == b.ChatRoot.Device && b.ParentRoot != b.ChatRoot
}

func validReceipt(p Publication, r journal.RetirementReceipt) error {
	w := r.Write
	if !p.Binding.Valid() || !opaque.Valid(p.HandoffID) || p.ReceiptDigest == ([32]byte{}) || p.ReceiptDigest != r.PublicationDigest || w.Scope != (journal.Scope{
		ProfileID:         p.Binding.ProfileID,
		BackendGeneration: p.Binding.BackendGeneration,
	}) || w.Root != p.Binding.ChatRoot || w.Turns == nil || w.PreviousRevision >= math.MaxUint64-1 || w.Revision != w.PreviousRevision+1 {
		return domain.ErrHandoffInvalid
	}
	if len(w.Turns) == 0 {
		// Empty cannot explain any previous journal activity.
		if w.PreviousRevision != 0 {
			return domain.ErrHandoffRefused
		}
		return nil
	}
	if len(w.Turns) > turn.MaxRequests || w.PreviousRevision < 3*uint64(len(w.Turns)) {
		return domain.ErrHandoffNonempty
	}
	previousID := ""
	identities := make(map[turn.Identity]bool, len(w.Turns))
	acknowledgements := make(map[uint64]bool, len(w.Turns))
	cleanupRevisions := make(map[uint64]bool, len(w.Turns)*2)
	publications := make(map[[32]byte]bool)
	var storageRoot journal.Root
	for _, actual := range w.Turns {
		completed := CompletedRetained(actual, w.Scope, w.Root, w.PreviousRevision)
		if (!neverDispatched(actual, w.Scope) && !completed) || actual.Binding.OperationID <= previousID || actual.AcknowledgedRevision < 3 || actual.AcknowledgedRevision > w.PreviousRevision || acknowledgements[actual.AcknowledgedRevision] || cleanupRevisions[actual.AcknowledgedRevision] {
			return domain.ErrHandoffNonempty
		}
		if completed {
			p := actual.ResultPublication
			if publications[p.Digest] || (storageRoot != (journal.Root{}) && storageRoot != p.StorageRoot) {
				return domain.ErrHandoffNonempty
			}
			publications[p.Digest], storageRoot = true, p.StorageRoot
			for _, revision := range []uint64{actual.SettledRevision, actual.ReleasedRevision} {
				if acknowledgements[revision] || cleanupRevisions[revision] || revision == actual.AcknowledgedRevision {
					return domain.ErrHandoffNonempty
				}
				cleanupRevisions[revision] = true
			}
		}
		// Match the live queue's logical-turn uniqueness as well as operation order.
		logical := actual.Snapshot.Identity
		logical.OperationID = ""
		if identities[logical] {
			return domain.ErrHandoffNonempty
		}
		identities[logical] = true
		acknowledgements[actual.AcknowledgedRevision] = true
		previousID = actual.Binding.OperationID
	}
	return nil
}

// Exact projection excludes even stale reservation/provider/call evidence hidden
// behind false flags. Closure and original ACK revisions come from the actual
// owner's callback; native successor qualification checks the original journal.
// This admits no restored handles, conversation history or result bytes.
func neverDispatched(actual journal.RetirementTurn, scope journal.Scope) bool {
	b := actual.Binding
	if b.ProfileID != scope.ProfileID || b.BackendGeneration != scope.BackendGeneration || b.TurnGeneration == 0 {
		return false
	}
	for _, id := range []string{b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID, actual.Snapshot.Result.ID} {
		if !opaque.Valid(id) {
			return false
		}
	}
	want := turn.Snapshot{
		Identity: turn.Identity{
			ProfileID:   b.ProfileID,
			OwnerID:     b.OwnerID,
			SessionID:   b.SessionID,
			TaskID:      b.TaskID,
			TurnID:      b.TurnID,
			OperationID: b.OperationID,
			Generation:  b.TurnGeneration,
		},
		Phase:     turn.Cancelled,
		HasResult: true,
		Result: turn.Result{
			ID:      actual.Snapshot.Result.ID,
			Outcome: turn.CancelledOutcome,
			Code:    "NOT_DISPATCHED",
		},
		DeliveryAcknowledged: true,
		LifecycleSettled:     true,
	}
	return actual.Snapshot == want && actual.SettledRevision == 0 && actual.ReleasedRevision == 0 && actual.Quiescence == (turn.QuiescenceEvidence{}) && actual.Disposal == (turn.DisposalEvidence{}) && actual.ResultPublication == (journal.ResultPublication{})
}

// This closed branch accepts only ordinary completed provider turns. Refused,
// failed, cancelled, unknown, unacknowledged or memory-only delivery remains
// outside the supported handoff. The actual origin supplies the receipt; native
// successor qualification still joins every field to the original journal.
func CompletedRetained(actual journal.RetirementTurn, scope journal.Scope, root journal.Root, previousRevision uint64) bool {
	b, view := actual.Binding, actual.Snapshot
	if b.ProfileID != scope.ProfileID || b.BackendGeneration != scope.BackendGeneration || b.TaskEpoch == 0 || b.TurnGeneration == 0 {
		return false
	}
	for _, id := range []string{b.OwnerID, b.SessionID, b.TaskID, b.ParticipantID, b.TurnID, b.OperationID, view.Binding.Document.ViewID, view.Binding.Document.ConversationID} {
		if !opaque.Valid(id) {
			return false
		}
	}
	i := turn.Identity{
		ProfileID:   b.ProfileID,
		OwnerID:     b.OwnerID,
		SessionID:   b.SessionID,
		TaskID:      b.TaskID,
		TurnID:      b.TurnID,
		OperationID: b.OperationID,
		Generation:  b.TurnGeneration,
	}
	r := view.Reservation
	if r.Identity != i || r.BackendGeneration != scope.BackendGeneration || r.Ordinal < 1 || r.Ordinal > turn.Slots || r.Generation == 0 || view.Binding.Reservation != r {
		return false
	}
	d := view.Binding.Document
	if d.ProviderState != turn.ProviderBound || d.ViewGeneration == 0 || d.DocumentGeneration == 0 {
		return false
	}
	if view.DeltaCount == 0 || view.LastSequence < view.DeltaCount {
		return false
	}
	want := turn.Snapshot{
		Identity:     i,
		Phase:        turn.Delivered,
		Reserved:     true,
		Reservation:  r,
		Bound:        true,
		Binding:      view.Binding,
		SendIntent:   true,
		Accepted:     true,
		DeltaCount:   view.DeltaCount,
		LastSequence: view.LastSequence,
		HasResult:    true,
		Result: turn.Result{
			ID:      b.OperationID,
			Outcome: turn.Completed,
			Code:    "PROVIDER_COMPLETED",
		},
		DeliveryAcknowledged: true,
		LifecycleSettled:     true,
	}
	if view != want || actual.Disposal != (turn.DisposalEvidence{}) || !actual.Quiescence.Confirmed || actual.Quiescence.Binding != view.Binding || actual.Quiescence.ResultID != view.Result.ID || actual.Quiescence.Sequence <= view.LastSequence {
		return false
	}
	if actual.AcknowledgedRevision == 0 || actual.SettledRevision == 0 || actual.ReleasedRevision <= actual.AcknowledgedRevision || actual.ReleasedRevision <= actual.SettledRevision || actual.ReleasedRevision > previousRevision {
		return false
	}
	return actual.ResultPublication.Valid() && actual.ResultPublication.Root == root
}
