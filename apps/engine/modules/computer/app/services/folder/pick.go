package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// PickCommand keeps what the picker answered, with the facts as they are now.
type PickCommand struct {
	Facts  rules.Facts
	Picked rules.Picked
}

// PickResult names the pending pick.
type PickResult struct {
	connector.Outcome
	SelectionID, DisplayPath string
}

// Pick keeps the one pending pick, for one use within its lifetime.
func (s *Service) Pick(_ context.Context, command PickCommand) (*PickResult, error) {
	if code := command.Picked.Refusal(); code != "" {
		return &PickResult{Outcome: connector.Declined(code)}, nil
	}
	if command.Facts.Closed {
		return &PickResult{Outcome: connector.Declined(rules.CodeAuthority)}, nil
	}
	id := s.deps.NewID()
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = &pick{id: id, picked: command.Picked, until: s.deps.Now().Add(rules.PickLifetime)}
	return &PickResult{Outcome: connector.Succeeded(), SelectionID: id, DisplayPath: command.Picked.Root}, nil
}

// pick is the one pending pick.
type pick struct {
	id     string
	picked rules.Picked
	until  time.Time
}

// take consumes the pending pick, whatever the asked one is.
func (s *Service) take(id string) *rules.Picked {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.picked
	s.picked = nil
	if held == nil || held.id != id || rules.Expired(held.until, s.deps.Now()) {
		return nil
	}
	return &held.picked
}
