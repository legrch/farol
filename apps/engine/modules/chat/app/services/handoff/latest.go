package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// latest selects a completed retained predecessor for the current reader owner
// and one exact provider CID. It returns the existing history reference only:
// durable payload/anchors still require Read, and fresh Send admission must
// independently verify current controls and the live provider tail.
func (r *HistoryReader) latest(ctx context.Context, conversationID string) (*HistorySummary, error) {
	if !opaque.Valid(conversationID) {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil {
		if err := r.current(ctx, lease, scope); err != nil {
			return nil, err
		}
		return nil, nil
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var match *repo.HistoryMatch
	if err == nil {
		match, err = r.store.HistoryTail(ctx, r.origin.anchor, scope.OwnerID, conversationID)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	var out *HistorySummary
	if match != nil {
		v := *match
		if !r.match(v, scope) || v.Turn.Snapshot.Binding.Document.ConversationID != conversationID {
			return nil, Refused
		}
		out = &HistorySummary{Key: repo.HistoryKey{BackendGeneration: v.Turn.Binding.BackendGeneration, OperationID: v.Turn.Binding.OperationID}, Binding: v.Turn.Binding, ResultID: v.Turn.Snapshot.Result.ID, ProviderConversationID: conversationID}
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}
