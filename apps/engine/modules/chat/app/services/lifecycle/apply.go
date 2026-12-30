package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ApplyCommand names the admitted turn and its one closed transition.
type ApplyCommand struct {
	Admission *Handle
	Change    Change
}

// ApplyResult is the turn as its committed journal entry left it.
type ApplyResult struct{ Turn turn.Snapshot }

func (s *Service) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	view, err := s.transition(ctx, cmd.Admission, cmd.Change)
	if err != nil {
		return nil, err
	}
	return &ApplyResult{Turn: *view}, nil
}

// Action describes closed, content-free transitions. Browser dispatch, result
// retention and cancellation have separate owning methods. Apply persists
// metadata outside the gate; it cannot execute native/browser/tool effects.
type Action string

const (
	Enqueue         Action = "enqueue"
	Accept          Action = "accept"
	AwaitOwner      Action = "await-owner"
	Resume          Action = "resume"
	Delta           Action = "delta"
	RequestComputer Action = "request-computer"
	ResolveComputer Action = "resolve-computer"
	Acknowledge     Action = "acknowledge"
	Settle          Action = "settle"
	SettlePrepared  Action = "settle-prepared"
	Release         Action = "release"
)

type Change struct {
	Action           Action
	Binding          turn.Binding
	Reservation      turn.Reservation
	Sequence         uint64
	CallID, ResultID string
	Quiescence       turn.QuiescenceEvidence
	Disposal         turn.DisposalEvidence
}

func (s *Service) transition(ctx context.Context, h *Handle, change Change) (*turn.Snapshot, error) {
	m, err := s.stage(ctx, h, false, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := apply(q, h.fixed, change)
		return repo.JournalEntry{Binding: h.fixed, Kind: string(change.Action), Before: before, After: after, CallID: change.CallID, Quiescence: change.Quiescence, Disposal: change.Disposal, Closed: h.closed}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	view := m.entry.After
	return &view, nil
}
