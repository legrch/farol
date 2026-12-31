package history

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ListQuery selects a page by its offset only.
type ListQuery struct{ Offset uint32 }

type ListResult struct {
	Offset, Total uint32
	Entries       []Entry
}

func (r *Service) List(ctx context.Context, query ListQuery) (*ListResult, error) {
	offset := query.Offset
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
		return &ListResult{Entries: []Entry{}}, nil
	}
	var page *repo.HistoryPage
	err = r.deps.Origin.WithCurrent(ctx, func() error { return r.currentLocked(ctx, lease, scope) }, func(history repo.HandoffHistoryStore) (err error) {
		page, err = history.HistoryPage(ctx, repo.HistoryPageParams{Anchor: r.deps.Origin.Anchor(), OwnerID: scope.OwnerID, Offset: offset})
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if page == nil || page.Anchor != r.deps.Origin.Anchor() || page.Offset != offset || page.Total > journal.MaxRetainedResults || offset > page.Total || page.Entries == nil || len(page.Entries) != int(min(uint32(repo.HistoryPageSize), page.Total-offset)) {
		return nil, domain.ErrHandoffRefused
	}
	out := &ListResult{Offset: offset, Total: page.Total, Entries: make([]Entry, 0, len(page.Entries))}
	seen := make(map[handoff.HistoryKey]bool, len(page.Entries))
	for _, v := range page.Entries {
		key := handoff.HistoryKey{BackendGeneration: v.Turn.Binding.BackendGeneration, OperationID: v.Turn.Binding.OperationID}
		if !r.match(v, scope) || seen[key] {
			return nil, domain.ErrHandoffRefused
		}
		seen[key] = true
		out.Entries = append(out.Entries, Entry{Binding: v.Turn.Binding, ResultID: v.Turn.Snapshot.Result.ID, ProviderConversationID: v.Turn.Snapshot.Binding.Document.ConversationID})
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
