package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func (r *HistoryReader) match(v repo.HistoryMatch, scope capability.HistoryReadScope) bool {
	b := v.Origin.Binding
	current := r.origin.anchor.Consumption.NextBinding
	return v.Anchor == r.origin.anchor && b.Valid() && opaque.Valid(v.Origin.HandoffID) && v.Origin.ReceiptDigest != ([32]byte{}) &&
		b.ProfileID == scope.ProfileID && b.BackendGeneration != scope.BackendGeneration && b.BuildID == current.BuildID && b.ParentRoot == current.ParentRoot && b.ChatRoot == current.ChatRoot &&
		v.Turn.Binding.OwnerID == scope.OwnerID && domainhandoff.CompletedRetained(v.Turn, journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, b.ChatRoot, v.PreviousRevision)
}

// readRetained is shared by Read and predecessor minting. The caller has
// validated the match and current lease after selection. Keep result binding,
// payload and conversation verification identical for both read surfaces.
func (r *HistoryReader) readRetained(ctx context.Context, lease capability.HistoryReadLease, scope capability.HistoryReadScope, v repo.HistoryMatch) (*store.RetainRequest, error) {
	read := store.ResultRead{Binding: v.Turn.Binding, Result: v.Turn.Snapshot.Result, Publication: v.Turn.ResultPublication}
	retained, err := r.deps.Results.Read(ctx, read)
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if retained == nil || retained.Binding != read.Binding || retained.Result != read.Result || len(retained.Payload) > r.deps.ResultBytesLimit || !retained.Conversation.Valid(retained.Result, retained.Payload) || !retained.Conversation.Complete || retained.Conversation.ProviderConversationID != v.Turn.Snapshot.Binding.Document.ConversationID {
		return nil, Refused
	}
	return retained, nil
}
