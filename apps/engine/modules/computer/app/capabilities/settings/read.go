package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Reading is the slot of a composition: ok, unavailable or unsupported.
type Reading struct {
	Status   string
	Snapshot delivery.Snapshot
	// Folders is every approved folder with when it last passed its check.
	Folders map[string]string
}

// Read answers the slot only while the file still holds what is current.
func (s *Capability) Read(ctx context.Context, scope settings.Scope) *Reading {
	defer s.enter(context.WithoutCancel(ctx))()
	unavailable := &Reading{Status: "unavailable"}
	if !s.readable(ctx) {
		return unavailable
	}
	current := s.current()
	if s.lost() || current == nil || ctx.Err() != nil {
		return unavailable
	}
	saved, err := s.deps.Documents.LoadDocument()
	// A loss is marked without a turn, so it can arrive during the reading.
	if err != nil || ctx.Err() != nil || saved == nil || !document.Same(saved, current) || s.unmoved(current) != nil {
		return unavailable
	}
	snapshot, err := settings.Project(current, scope)
	switch {
	case s.unmoved(current) != nil:
		return unavailable
	case err != nil:
		return &Reading{Status: "unsupported"}
	}
	return &Reading{
		Status:   "ok",
		Snapshot: snapshot,
		Folders:  settings.FolderChecks(current),
	}
}
