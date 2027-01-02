package archive

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

type ListArchivedResultsQuery struct {
	After string
}

type ListArchivedResultsResult struct {
	Observation string
	Entries     []Summary
	Next        string
	Unresolved  bool
}

func (s *Service) ListArchivedResults(ctx context.Context, q ListArchivedResultsQuery) (*ListArchivedResultsResult, error) {
	if q.After != "" && !digest.Valid(q.After) {
		return nil, Invalid
	}
	lease, scope, err := s.admit(ctx)
	if err != nil {
		return nil, err
	}
	page, err := s.deps.Store.ListStoredReplies(ctx, repoport.ArchiveListSelection{
		ProfileID: scope.ProfileID,
		OwnerID:   scope.OwnerID,
		After:     q.After,
	})
	if err != nil {
		return nil, Unavailable
	}
	if recheck(ctx, lease, scope) != nil {
		return nil, Refused
	}
	if page == nil || page.Entries == nil || len(page.Entries) > repoport.ArchivePageSize || page.Next != "" && (len(page.Entries) != repoport.ArchivePageSize || page.Next != page.Entries[len(page.Entries)-1].Key) {
		return nil, Refused
	}
	out := &ListArchivedResultsResult{
		Observation: Observation,
		Entries:     make([]Summary, 0, len(page.Entries)),
		Next:        page.Next,
		Unresolved:  page.Unresolved,
	}
	previous := q.After
	for _, v := range page.Entries {
		if !validSummary(v) || v.ProfileID != scope.ProfileID || v.OwnerID != scope.OwnerID || v.Key <= previous {
			return nil, Refused
		}
		previous = v.Key
		out.Entries = append(out.Entries, summarize(v))
	}
	if recheck(ctx, lease, scope) != nil {
		return nil, Refused
	}
	return out, nil
}

// Summary is an immutable observation DTO. It deliberately has no publication,
// acknowledgement, live binding, provider capability or completed-result flag.
type Summary struct {
	Key               string
	BackendGeneration string
	OperationID       string
	ResultID          string
	ConversationID    string
	RecordedOutcome   string
	Bytes             int
	Digest            [32]byte
}
