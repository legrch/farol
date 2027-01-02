package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// PickCommand keeps what the picker answered.
type PickCommand struct {
	Picked folder.Picked
}

// PickResult names the pending pick.
type PickResult struct {
	connector.Outcome
	SelectionID string
	DisplayPath string
}

// Pick keeps the one pending pick, for one use within its lifetime.
func (s *Capability) Pick(_ context.Context, cmd PickCommand) (*PickResult, error) {
	if code := cmd.Picked.Refusal(); code != "" {
		return &PickResult{Outcome: connector.Declined(code)}, nil
	}
	if s.deps.Desktop.LaunchFacts().Closed {
		return &PickResult{Outcome: connector.Declined(folder.CodeAuthority)}, nil
	}
	id := s.deps.IDs.NewID()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.picked = &pick{
		id:     id,
		picked: cmd.Picked,
		until:  s.deps.Now().Add(folder.PickLifetime),
	}
	return &PickResult{
		Outcome:     connector.Succeeded(),
		SelectionID: id,
		DisplayPath: cmd.Picked.Root,
	}, nil
}
