package history

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// ReadQuery names one earlier result by its original key.
type ReadQuery struct{ BackendGeneration, OperationID string }

type ReadResult struct{ Result domainconversation.Result }

func (r *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	key := domainhandoff.HistoryKey(query)
	if !opaque.Valid(key.BackendGeneration) || !opaque.Valid(key.OperationID) {
		return nil, domainhandoff.Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.deps.Origin == nil || key.BackendGeneration == scope.BackendGeneration {
		return nil, domainhandoff.Refused
	}
	var match *repo.HistoryMatch
	err = r.deps.Origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, scope) }, func(history repo.HandoffHistoryStore) (err error) {
		match, err = history.HistoryFind(ctx, r.deps.Origin.Anchor(), scope.OwnerID, key)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if match == nil {
		return nil, domainhandoff.Refused
	}
	v := *match
	if !r.match(v, scope) || v.Turn.Binding.BackendGeneration != key.BackendGeneration || v.Turn.Binding.OperationID != key.OperationID {
		return nil, domainhandoff.Refused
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
	return &ReadResult{Result: *out}, nil
}

// readRetained checks the stored result of a match. The caller has validated the
// match and current lease after selection.
func (r *Service) readRetained(ctx context.Context, lease capability.HistoryReadLease, scope capability.HistoryReadScope, v repo.HistoryMatch) (*store.RetainRequest, error) {
	read := store.ResultRead{Binding: v.Turn.Binding, Result: v.Turn.Snapshot.Result, Publication: v.Turn.ResultPublication}
	retained, err := r.deps.Results.Read(ctx, read)
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if retained == nil || retained.Binding != read.Binding || retained.Result != read.Result || len(retained.Payload) > r.deps.ResultBytesLimit || !retained.Conversation.Valid(retained.Result, retained.Payload) || !retained.Conversation.Complete || retained.Conversation.ProviderConversationID != v.Turn.Snapshot.Binding.Document.ConversationID {
		return nil, domainhandoff.Refused
	}
	return retained, nil
}
