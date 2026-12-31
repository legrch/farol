package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// RetractCommand says that the announced change was not made. Unknown says that
// nobody knows what became of what was asked before it, such as a Stop.
type RetractCommand struct{ Unknown bool }

// RetractResult is its answer.
type RetractResult struct {
	// Code is what the answer to the command has to say instead of its own code:
	// what the owner took away is held by this engine alone, so that a restart of
	// Farol may give it back. It is empty where the mark holds it, or nothing does.
	Code string
}

// Retract takes the announced change off the mark, or holds it where the answer
// to it is unknown. What was not saved before it stays.
func (s *Service) Retract(ctx context.Context, command RetractCommand) (*RetractResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	announced := s.announced
	if !command.Unknown || announced == nil {
		s.finish()
		// A lost writer took it as missed when it was announced. As there, the
		// loss may have withdrawn nothing yet.
		if command.Unknown && byOwner(ctx) && s.lost() {
			_ = s.fence(ctx)
			if s.heldAlone() {
				return &RetractResult{Code: heldHere[Unknown]}, nil
			}
		}
		return &RetractResult{}, nil
	}
	s.announced = nil
	s.retain(ctx, *announced)
	if s.unkept(announced) {
		return &RetractResult{Code: heldHere[Unknown]}, nil
	}
	return &RetractResult{}, nil
}

// retain holds a change of the owner that did not reach the writer, and
// withdraws what is published, which grants what he took away. The approval is
// owed, so that the next reading of the file judges it.
func (s *Service) retain(ctx context.Context, taken settings.Reduction) {
	s.asked = s.asked.With(taken, true)
	s.settleMark()
	s.inherited = true
	s.mu.lock()
	s.owed, s.heldBack = true, false
	s.mu.unlock()
	if current := s.current(); s.lost() {
		// The state says what came of it.
		_ = s.fence(ctx)
	} else if current != nil && !s.asked.Covered(s.floored(current)) && s.doubted == nil && s.authority != nil {
		// Also while a Stop restricts: that refuses every read by itself, but only
		// for as long as it lasts, and what is shown as served goes at once.
		_ = s.unpublish(ctx)
	}
	s.judge()
}

// miss keeps a change of the owner that a lost writer refused, for the next
// start: compared with the file, which may still be read.
func (s *Service) miss(ctx context.Context, change settings.Change) {
	saved, err := s.deps.Documents.Load()
	if err != nil || saved == nil {
		s.asked = s.asked.With(settings.Reduction{}, true)
		s.holdBack()
		return
	}
	s.inherit(ctx, saved, change)
}
