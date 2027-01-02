package history

import (
	"context"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// ReadAnswerQuery names one earlier result by its original key.
type ReadAnswerQuery struct {
	BackendGeneration string
	OperationID       string
}

type ReadAnswerResult struct {
	Result conversation.Result
}

func (r *Service) ReadAnswer(ctx context.Context, q ReadAnswerQuery) (*ReadAnswerResult, error) {
	key := handoff.HistoryKey(q)
	if !opaque.Valid(key.BackendGeneration) || !opaque.Valid(key.OperationID) {
		return nil, domain.ErrHandoffInvalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.deps.Origin == nil || key.BackendGeneration == scope.BackendGeneration {
		return nil, domain.ErrHandoffRefused
	}
	var match *repoport.HistoryMatch
	err = r.deps.Origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, scope) }, func(history repoport.HandoffHistoryStore) (err error) {
		match, err = history.FindHistory(ctx, repoport.FindHistoryParams{
			Anchor:  r.deps.Origin.Anchor(),
			OwnerID: scope.OwnerID,
			Key:     key,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if match == nil {
		return nil, domain.ErrHandoffRefused
	}
	v := *match
	if !r.match(v, scope) || v.Turn.Binding.BackendGeneration != key.BackendGeneration || v.Turn.Binding.OperationID != key.OperationID {
		return nil, domain.ErrHandoffRefused
	}
	retained, err := r.readRetained(ctx, lease, scope, v)
	if err != nil {
		return nil, err
	}
	c := retained.Conversation
	out := &conversation.Result{
		Binding:                retained.Binding,
		ResultID:               retained.Result.ID,
		ProviderConversationID: c.ProviderConversationID,
		ProviderUserTurnID:     c.ProviderUserTurnID,
		ProviderReplyID:        c.ProviderReplyID,
		Requested:              c.Requested,
		Observed:               c.Observed,
		Evidence:               c.Evidence,
		Text:                   string(retained.Payload),
		Phase:                  string(v.Turn.Snapshot.Phase),
		Outcome:                string(retained.Result.Outcome),
		Code:                   retained.Result.Code,
		Complete:               true,
		Acknowledged:           true,
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return &ReadAnswerResult{Result: *out}, nil
}

// readRetained checks the stored result of a match. The caller has validated the
// match and current lease after selection.
func (r *Service) readRetained(ctx context.Context, lease capabilityport.HistoryReadLease, scope capabilityport.HistoryReadScope, v repoport.HistoryMatch) (*repoport.RetainResultParams, error) {
	read := repoport.ReadResultParams{
		Binding:     v.Turn.Binding,
		Result:      v.Turn.Snapshot.Result,
		Publication: v.Turn.ResultPublication,
	}
	retained, err := r.deps.Results.ReadResult(ctx, read)
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if retained == nil || retained.Binding != read.Binding || retained.Result != read.Result || len(retained.Payload) > r.deps.ResultBytesLimit || !retained.Conversation.Valid(retained.Result, retained.Payload) || !retained.Conversation.Complete || retained.Conversation.ProviderConversationID != v.Turn.Snapshot.Binding.Document.ConversationID {
		return nil, domain.ErrHandoffRefused
	}
	return retained, nil
}
