package checkpoint

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// OriginalResults names owner-qualified terminal publications. It must also
// supply original prompts/tool rounds; retained answer text cannot invent them.
type OriginalResults interface {
	Original(context.Context, budget.Binding) (OriginalSnapshot, error)
	CheckOriginal(context.Context, budget.Binding, uint64) error
}
type OriginalSnapshot struct {
	Source  budget.Source
	Replies []RetainedReply
}
type RetainedReply struct {
	EventID string
	Read    store.ResultRead
}

// ResultsSource reuses the actual Chat DurableResults read port for completed
// answer payloads. Unresolved tool transcripts remain in the original source.
// It does not scan storage or qualify orphan records as accepted results.
type ResultsSource struct {
	Originals OriginalResults
	Results   store.DurableResults
}

func (a ResultsSource) Read(ctx context.Context, b budget.Binding) (budget.Source, error) {
	if ctx == nil || ctx.Err() != nil || a.Originals == nil || a.Results == nil || !b.Valid() {
		return budget.Source{}, domaincheckpoint.Invalid
	}
	snap, err := a.Originals.Original(ctx, b)
	if err != nil {
		return budget.Source{}, domaincheckpoint.Unavailable
	}
	s := snap.Source
	s.Events = append([]budget.Event{}, s.Events...)
	if s.Binding != b || s.Revision == 0 || len(s.Events) > budget.MaxEvents || len(snap.Replies) > len(s.Events) || a.Originals.CheckOriginal(ctx, b, s.Revision) != nil || ctx.Err() != nil {
		return budget.Source{}, budget.Stale
	}
	index := map[string]int{}
	for i, e := range s.Events {
		if _, ok := index[e.ID]; ok {
			return budget.Source{}, domaincheckpoint.Invalid
		}
		index[e.ID] = i
	}
	seen := map[string]bool{}
	for _, reply := range snap.Replies {
		i, ok := index[reply.EventID]
		if !ok || seen[reply.EventID] {
			return budget.Source{}, domaincheckpoint.Invalid
		}
		seen[reply.EventID] = true
		e := s.Events[i]
		read := reply.Read
		binding := read.Binding
		if e.Kind != budget.Assistant || e.Text != "" || binding.ProfileID != b.ProfileID || binding.BackendGeneration != b.BackendGeneration || binding.OwnerID != b.OwnerID || e.Turn != (budget.Turn{SessionID: binding.SessionID, TaskID: binding.TaskID, TaskEpoch: binding.TaskEpoch, ParticipantID: binding.ParticipantID, TurnID: binding.TurnID, OperationID: binding.OperationID, TurnGeneration: binding.TurnGeneration}) || read.Result.Outcome != turn.Completed {
			return budget.Source{}, domaincheckpoint.Invalid
		}
		retained, err := a.Results.Read(ctx, read)
		if err != nil || retained == nil || ctx.Err() != nil || a.Originals.CheckOriginal(ctx, b, s.Revision) != nil {
			return budget.Source{}, domaincheckpoint.Unavailable
		}
		if retained.Binding != read.Binding || retained.Result != read.Result || len(retained.Payload) > budget.MaxEventBytes || !retained.Conversation.Valid(retained.Result, retained.Payload) || !retained.Conversation.Complete {
			return budget.Source{}, domaincheckpoint.Invalid
		}
		selection := retained.Conversation.Requested
		if selection.AccountID != b.AccountID || selection.Provider != b.Provider || selection.ModelID != b.ModelID || selection.Effort != b.Effort {
			return budget.Source{}, budget.Stale
		}
		s.Events[i].Text = string(retained.Payload)
	}
	if ctx.Err() != nil || a.Originals.CheckOriginal(ctx, b, s.Revision) != nil {
		return budget.Source{}, budget.Stale
	}
	return s, nil
}
func (a ResultsSource) Check(ctx context.Context, r budget.SourceRef) error {
	if a.Originals == nil || ctx == nil || ctx.Err() != nil || !r.Valid() {
		return domaincheckpoint.Invalid
	}
	return a.Originals.CheckOriginal(ctx, r.Binding, r.Revision)
}
