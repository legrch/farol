package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

type HistoryListing struct {
	Offset, Total uint32
	Entries       []HistorySummary
}

func (r *HistoryReader) List(ctx context.Context, offset uint32) (*HistoryListing, error) {
	if offset > journal.MaxRetainedResults {
		return nil, Invalid
	}
	lease, scope, err := r.admit(ctx)
	if err != nil {
		return nil, err
	}
	if r.origin == nil {
		if offset != 0 {
			return nil, Invalid
		}
		if err := r.current(ctx, lease, scope); err != nil {
			return nil, err
		}
		return &HistoryListing{Entries: []HistorySummary{}}, nil
	}
	s := r.origin.owner
	s.guard.Lock()
	err = r.currentLocked(ctx, lease, scope)
	var page *repo.HistoryPage
	if err == nil {
		page, err = r.store.HistoryPage(ctx, r.origin.anchor, scope.OwnerID, offset)
	}
	s.guard.Unlock()
	if err != nil {
		return nil, err
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	if page == nil || page.Anchor != r.origin.anchor || page.Offset != offset || page.Total > journal.MaxRetainedResults || offset > page.Total || page.Entries == nil || len(page.Entries) != int(min(uint32(repo.HistoryPageSize), page.Total-offset)) {
		return nil, Refused
	}
	out := &HistoryListing{Offset: offset, Total: page.Total, Entries: make([]HistorySummary, 0, len(page.Entries))}
	seen := make(map[domainhandoff.HistoryKey]bool, len(page.Entries))
	for _, v := range page.Entries {
		key := domainhandoff.HistoryKey{BackendGeneration: v.Turn.Binding.BackendGeneration, OperationID: v.Turn.Binding.OperationID}
		if !r.match(v, scope) || seen[key] {
			return nil, Refused
		}
		seen[key] = true
		out.Entries = append(out.Entries, HistorySummary{Key: key, Binding: v.Turn.Binding, ResultID: v.Turn.Snapshot.Result.ID, ProviderConversationID: v.Turn.Snapshot.Binding.Document.ConversationID})
	}
	if err := r.current(ctx, lease, scope); err != nil {
		return nil, err
	}
	return out, nil
}
