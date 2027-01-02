package history

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ListAnswersQuery selects a page by its offset only.
type ListAnswersQuery struct {
	Offset uint32
}

type ListAnswersResult struct {
	Offset  uint32
	Total   uint32
	Entries []Entry
}

func (r *Service) ListAnswers(ctx context.Context, q ListAnswersQuery) (*ListAnswersResult, error) {
	offset := q.Offset
	if offset > journal.MaxRetainedResults {
		return nil, domain.ErrHandoffInvalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.deps.Origin == nil {
		if offset != 0 {
			return nil, domain.ErrHandoffInvalid
		}
		if err := r.current(ctx, lease, scope); err != nil {
			return nil, err
		}
		return &ListAnswersResult{Entries: []Entry{}}, nil
	}
	var page *repoport.HistoryPage
	err = r.deps.Origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, scope) }, func(history repoport.HandoffHistoryStore) (err error) {
		page, err = history.ReadHistoryPage(ctx, repoport.ReadHistoryPageParams{
			Anchor:  r.deps.Origin.Anchor(),
			OwnerID: scope.OwnerID,
			Offset:  offset,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if page == nil || page.Anchor != r.deps.Origin.Anchor() || page.Offset != offset || page.Total > journal.MaxRetainedResults || offset > page.Total || page.Entries == nil || len(page.Entries) != int(min(uint32(repoport.HistoryPageSize), page.Total-offset)) {
		return nil, domain.ErrHandoffRefused
	}
	out := &ListAnswersResult{
		Offset:  offset,
		Total:   page.Total,
		Entries: make([]Entry, 0, len(page.Entries)),
	}
	seen := make(map[handoff.HistoryKey]bool, len(page.Entries))
	for _, v := range page.Entries {
		key := handoff.HistoryKey{
			BackendGeneration: v.Turn.Binding.BackendGeneration,
			OperationID:       v.Turn.Binding.OperationID,
		}
		if !r.match(v, scope) || seen[key] {
			return nil, domain.ErrHandoffRefused
		}
		seen[key] = true
		out.Entries = append(out.Entries, Entry{
			Binding:                v.Turn.Binding,
			ResultID:               v.Turn.Snapshot.Result.ID,
			ProviderConversationID: v.Turn.Snapshot.Binding.Document.ConversationID,
		})
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}

// Entry is an original completed result reference; its generation and operation
// are in its binding. It contains no payload, physical publication, live handle,
// admission or provider command.
type Entry struct {
	Binding                turn.TurnBinding
	ResultID               string
	ProviderConversationID string
}
