package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// AnnounceCommand is a change of the owner that is about to be made.
type AnnounceCommand struct {
	Change     settings.Change
	Generation *uint64
}

// AnnounceResult is its answer.
type AnnounceResult struct{}

// Announce raises the mark for a change that takes something away, before
// anything is stopped for it: whatever ends Farol from there on leaves the mark
// or the saved change. The change itself, or Retract, follows it.
func (s *Service) Announce(ctx context.Context, command AnnounceCommand) (*AnnounceResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	switch {
	case !byOwner(ctx) || command.Change == nil:
	case command.Generation != nil && (!s.readable() || !matchesGeneration(s.current(), command.Generation)):
		// A stale guide step has no reduction to mark.
	case s.lost():
		s.miss(ctx, command.Change)
		s.record()
		s.judge()
	default:
		// Over a file that cannot be read, the last document known is compared.
		s.readable()
		if s.announced = s.lowers(command.Change); s.announced != nil {
			s.record()
		}
	}
	return &AnnounceResult{}, nil
}

// lowers is what the owner's change is to take away from the last document
// known, nil where that is nothing of what he chose.
func (s *Service) lowers(change settings.Change) *settings.Reduction {
	current := s.current()
	if current == nil {
		return nil
	}
	before := s.floored(current)
	s.mu.lock()
	floor := s.floor
	s.mu.unlock()
	// Whether the connector stops is not known yet, and is no part of what the
	// change takes away.
	candidate, err := settings.Publication(before, change, settings.Write{Floor: floor, Unstopped: true})
	if err != nil || !settings.TakenByChoice(before, candidate) {
		return nil
	}
	return &settings.Reduction{Before: before, Lowered: candidate}
}

// unheard refuses a change over a file that a write left unread. What the owner
// was to take away with it is held.
func (s *Service) unheard(ctx context.Context, change settings.Change) Outcome {
	code := codeReadFailed
	if byOwner(ctx) && change != nil {
		if taken := s.lowers(change); taken != nil {
			s.announced = nil
			s.retain(ctx, *taken)
			if s.unkept(taken) {
				code = heldHere[Refused]
			}
		}
	}
	return s.refused(code)
}
