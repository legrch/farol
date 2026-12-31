package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retirement can wait for an occupied writer. It ends a never-started turn
// with its terminal frame in the same publication.
func (h *Handle) cancelUnstarted(ctx context.Context) error {
	s := h.owner
	var frames *stream.Buffer
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		if before.Reserved || before.SendIntent {
			return repo.JournalEntry{}, turn.Transition
		}
		after, err := q.Cancel(h.fixed.Identity(), h.fixed.OperationID)
		if err == nil {
			frames = h.frames.Clone()
			err = h.responses(frames).Failed(h.output, after.Result.Code)
		}
		if err == nil {
			h.closed, h.retirementCancel = true, true
		}
		return repo.JournalEntry{Binding: h.fixed, Kind: journal.Cancel, Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return err
	}
	m.frames = frames
	return s.commit(ctx, m, true)
}
