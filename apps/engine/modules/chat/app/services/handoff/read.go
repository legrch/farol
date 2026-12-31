package handoff

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func (r *HistoryReader) Read(ctx context.Context, key domainhandoff.HistoryKey) (*domainconversation.Result, error) {
	if !opaque.Valid(key.BackendGeneration) || !opaque.Valid(key.OperationID) {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil || key.BackendGeneration == scope.BackendGeneration {
		return nil, Refused
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var match *repo.HistoryMatch
	if err == nil {
		match, err = r.store.HistoryFind(ctx, r.origin.anchor, scope.OwnerID, key)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if match == nil {
		return nil, Refused
	}
	v := *match
	if !r.match(v, scope) || v.Turn.Binding.BackendGeneration != key.BackendGeneration || v.Turn.Binding.OperationID != key.OperationID {
		return nil, Refused
	}
	retained, err := r.readRetained(ctx, lease, scope, v)
	if err != nil {
		return nil, err
	}
	c := retained.Conversation
	out := &domainconversation.Result{Binding: retained.Binding, ResultID: retained.Result.ID, ProviderConversationID: c.ProviderConversationID, ProviderUserTurnID: c.ProviderUserTurnID, ProviderReplyID: c.ProviderReplyID, Requested: c.Requested, Observed: c.Observed, Evidence: c.Evidence, Text: string(retained.Payload), Phase: string(v.Turn.Snapshot.Phase), Outcome: string(retained.Result.Outcome), Code: retained.Result.Code, Complete: true, Acknowledged: true}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}
