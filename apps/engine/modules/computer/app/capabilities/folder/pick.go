package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// PickCommand keeps what the picker answered, with the facts as they are now.
type PickCommand struct {
	Facts  folder.Facts
	Picked folder.Picked
}

// PickResult names the pending pick.
type PickResult struct {
	connector.Outcome
	SelectionID, DisplayPath string
}

// Pick keeps the one pending pick, for one use within its lifetime.
func (s *Capability) Pick(_ context.Context, command PickCommand) (*PickResult, error) {
	if code := command.Picked.Refusal(); code != "" {
		return &PickResult{Outcome: connector.Declined(code)}, nil
	}
	if command.Facts.Closed {
		return &PickResult{Outcome: connector.Declined(folder.CodeAuthority)}, nil
	}
	id := s.deps.NewID()
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = &pick{id: id, picked: command.Picked, until: s.deps.Now().Add(folder.PickLifetime)}
	return &PickResult{Outcome: connector.Succeeded(), SelectionID: id, DisplayPath: command.Picked.Root}, nil
}
