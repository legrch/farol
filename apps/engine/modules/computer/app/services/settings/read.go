package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ReadQuery reads the slot of a composition.
type ReadQuery struct{ Scope settings.Scope }

// ReadResult is ok, unavailable or unsupported.
type ReadResult struct {
	Status string
	Slot   settings.Slot
	// Folders is every approved folder with when it last passed its check.
	Folders map[string]string
}

// Read answers the slot only while the file still holds what is current.
func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	unavailable := &ReadResult{Status: "unavailable"}
	if !s.readable() {
		return unavailable, nil
	}
	current := s.current()
	if s.lost() || current == nil || ctx.Err() != nil {
		return unavailable, nil
	}
	saved, err := s.deps.Documents.Load()
	// A loss is marked without a turn, so it can arrive during the reading.
	if err != nil || ctx.Err() != nil || saved == nil || !document.Same(saved, current) || s.unmoved(current) != nil {
		return unavailable, nil
	}
	slot, err := settings.Project(current, query.Scope)
	switch {
	case s.unmoved(current) != nil:
		return unavailable, nil
	case err != nil:
		return &ReadResult{Status: "unsupported"}, nil
	}
	return &ReadResult{Status: "ok", Slot: slot, Folders: settings.FolderChecks(current)}, nil
}
