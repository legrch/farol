package publication

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// DeriveQuery is what one publication says for Task: its facts, nil for one that
// says nothing of Task, and the grant of the approval published with them.
type DeriveQuery struct {
	ProfileID string
	Facts     *publication.Facts
	Grant     publication.Grant
}

// DeriveResult is what the publication carries for Task. Neither value is an
// absent source, which clears an earlier one.
type DeriveResult struct {
	Selection *publication.Publication
	Read      *publication.Read
}

// derive asks the source's owner for the source of the facts, adds what was
// measured beside them and joins it with the grant. Every failure is a refusal:
// there is no fallback to an earlier source.
func (s *Service) derive(ctx context.Context, query DeriveQuery) (*DeriveResult, error) {
	facts := query.Facts
	if facts == nil {
		return &DeriveResult{}, nil
	}
	if s.sources == nil || ctx == nil || ctx.Err() != nil || facts.NowMillis < -int64(publication.MaxGeneration) || facts.NowMillis > int64(publication.MaxGeneration) {
		return nil, task.ErrUnavailable
	}
	source, read, err := s.sources.Source(ctx, facts.Snapshot, facts.NowMillis, query.Grant.JournalOnly)
	if ctx.Err() != nil || err != nil {
		return nil, task.ErrUnavailable
	}
	if source != nil {
		// Nothing of the controls is saved: they come beside the saved facts.
		if !source.WellFormed(query.Grant.JournalOnly) || !facts.Controls.WellFormed() {
			return nil, task.ErrUnavailable
		}
		source = source.With(facts.Controls)
	}
	selection, exact, err := publication.Join(query.ProfileID, source, read, query.Grant)
	if err != nil {
		return nil, err
	}
	return &DeriveResult{Selection: selection, Read: exact}, nil
}
