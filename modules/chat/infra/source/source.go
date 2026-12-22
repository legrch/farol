// Package source maps an original live Chat source lease. It owns no
// history database, conversation, account grant, checkpoint writer or dispatcher.
package source

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/budget"
	"github.com/legrch/farol/modules/chat/domain/checkpoint"
)

// DisclosureLease is issued by the existing selected-account owner. WithCurrent
// synchronously observes the SAME activation and full selected capability epoch,
// calling inspect exactly once under that owner's guard. The adapter cannot
// mint, refresh or reacquire it. Opaque IDs and stored selection are not grants.
// Callback bodies copy values only; they must not do IO or reenter either owner.
type DisclosureLease interface {
	WithCurrent(context.Context, func(budget.Binding) error) error
}

type Source struct {
	original   capability.ContextLease
	disclosure DisclosureLease
	binding    budget.Binding
	source     budget.Source
	reference  budget.SourceRef
}

var _ client.CheckpointSource = (*Source)(nil)

// New pins an original source and original disclosure lease. It never reads a
// completed-only catalogue or reconstructs discarded prompts/tool records.
func New(ctx context.Context, original capability.ContextLease, disclosure DisclosureLease, binding budget.Binding, digests client.IntentDigester) (*Source, error) {
	if ctx == nil || ctx.Err() != nil || original == nil || !original.Present() || disclosure == nil || !binding.Valid() || digests == nil {
		return nil, checkpoint.Invalid
	}
	s := &Source{original: original, disclosure: disclosure, binding: binding}
	if err := s.checkDisclosure(ctx); err != nil {
		return nil, err
	}
	var snapshot capability.ContextSnapshot
	calls := 0
	if err := original.WithCurrent(ctx, func(current capability.ContextSnapshot) error { calls++; snapshot = current; return nil }); err != nil || calls != 1 {
		return nil, budget.Stale
	}
	selection := snapshot.Selection
	if selection.AccountID != binding.AccountID || selection.Provider != binding.Provider || selection.ModelID != binding.ModelID || selection.Effort != binding.Effort || len(snapshot.Turns) == 0 {
		return nil, budget.Stale
	}
	s.source = budget.Source{Binding: binding, Revision: snapshot.Revision, Events: []budget.Event{}}
	for i, item := range snapshot.Turns {
		b := item.Binding
		if b.ProfileID != binding.ProfileID || b.BackendGeneration != binding.BackendGeneration || b.OwnerID != binding.OwnerID {
			return nil, budget.Stale
		}
		turn := budget.Turn{SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
		// Completed exchanges preserve the original provider event IDs. The last
		// unsent user event uses its actual original Chat admission's turn ID;
		// it is never presented as a provider/browser identifier or reply.
		userID := item.ProviderUserTurnID
		if !item.Complete {
			if i != len(snapshot.Turns)-1 {
				return nil, checkpoint.Invalid
			}
			userID = b.TurnID
		}
		s.source.Events = append(s.source.Events, budget.Event{ID: userID, Sequence: uint64(len(s.source.Events) + 1), Turn: turn, Kind: budget.User, Text: item.Prompt})
		if item.Complete {
			s.source.Events = append(s.source.Events, budget.Event{ID: item.ProviderReplyID, Sequence: uint64(len(s.source.Events) + 1), Turn: turn, Kind: budget.Assistant, Text: item.Text})
		}
	}
	raw, err := budget.CanonicalSource(s.source)
	if err != nil {
		return nil, err
	}
	if len(raw) > budget.MaxSourceBytes {
		return nil, budget.SourceLimit
	}
	digest, err := digests.Digest(raw)
	if err != nil || !budget.Digest(digest) {
		return nil, checkpoint.Invalid
	}
	first, last := s.source.Events[0], s.source.Events[len(s.source.Events)-1]
	s.reference = budget.SourceRef{Binding: binding, Revision: s.source.Revision, FirstSequence: first.Sequence, LastSequence: last.Sequence, FirstEventID: first.ID, LastEventID: last.ID, SHA256: digest}
	if err = s.checkCurrent(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Source) checkDisclosure(ctx context.Context) error {
	if s == nil || ctx == nil || ctx.Err() != nil || s.disclosure == nil {
		return budget.Stale
	}
	calls := 0
	err := s.disclosure.WithCurrent(ctx, func(now budget.Binding) error {
		calls++
		if calls != 1 || now != s.binding {
			return budget.Stale
		}
		return nil
	})
	if err != nil || calls != 1 || ctx.Err() != nil {
		return budget.Stale
	}
	return nil
}
func (s *Source) checkCurrent(ctx context.Context) error {
	if err := s.checkDisclosure(ctx); err != nil {
		return err
	}
	calls := 0
	if s.original == nil {
		return budget.Stale
	}
	if err := s.original.WithCurrent(ctx, func(capability.ContextSnapshot) error { calls++; return nil }); err != nil || calls != 1 {
		return budget.Stale
	}
	return s.checkDisclosure(ctx)
}
func (s *Source) Read(ctx context.Context, binding budget.Binding) (budget.Source, error) {
	if s == nil || binding != s.binding {
		return budget.Source{}, budget.Stale
	}
	if err := s.checkCurrent(ctx); err != nil {
		return budget.Source{}, err
	}
	copy := s.source
	copy.Events = append([]budget.Event{}, s.source.Events...)
	return copy, nil
}
func (s *Source) Check(ctx context.Context, reference budget.SourceRef) error {
	if s == nil || reference != s.reference {
		return budget.Stale
	}
	return s.checkCurrent(ctx)
}

// WithCurrent holds the exact original lifecycle source gate around a no-IO
// callback. It verifies the complete immutable source reference, not InputHash.
// This is a source fence only, not disclosure/dispatch authority. Composition
// must enter the SAME selected account's guard FIRST, then this source/Chat
// gate, matching existing Browser Send. It must not reacquire an earlier guard
// or reenter Read/Check, context/model services or either owner.
func (s *Source) WithCurrent(ctx context.Context, reference budget.SourceRef, inspect func() error) error {
	if s == nil || ctx == nil || ctx.Err() != nil || s.original == nil || inspect == nil || reference != s.reference {
		return budget.Stale
	}
	calls := 0
	err := s.original.WithCurrent(ctx, func(capability.ContextSnapshot) error {
		calls++
		if calls != 1 {
			return budget.Stale
		}
		return inspect()
	})
	if err != nil {
		return err
	}
	if calls != 1 || ctx.Err() != nil {
		return budget.Stale
	}
	return nil
}
