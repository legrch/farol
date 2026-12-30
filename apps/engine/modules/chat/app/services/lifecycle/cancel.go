package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// CancelCommand names the admitted turn and the result its cancellation takes.
// Only tests cancel here: they write the entries that a stored journal can hold.
type CancelCommand struct {
	Admission *Handle
	ResultID  string
}

type CancelResult struct{ Turn turn.Snapshot }

// Cancel withdraws membership under Gate before journal IO. If it overtakes a
// pending write/effect, it fences that write and leaves the owner unresolved;
// no second journal writer, compensating effect or optimistic absence is started.
func (s *Service) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	h, resultID := cmd.Admission, cmd.ResultID
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := q.Cancel(identity(h.fixed), resultID)
		return repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &CancelResult{Turn: m.entry.After}, nil
}
