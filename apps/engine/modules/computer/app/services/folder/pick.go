package folder

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// PickCommand keeps what the picker answered, with the facts as they are now.
type PickCommand struct {
	Facts  Facts
	Picked Picked
}

// PickResult names the pending pick.
type PickResult struct {
	Outcome
	SelectionID, DisplayPath string
}

// Pick keeps the one pending pick, for one use within its lifetime.
func (s *Service) Pick(_ context.Context, command PickCommand) (*PickResult, error) {
	if code := command.Picked.refusal(); code != "" {
		return &PickResult{Outcome: refused(code)}, nil
	}
	if command.Facts.Closed {
		return &PickResult{Outcome: refused(rules.CodeAuthority)}, nil
	}
	id := s.deps.NewID()
	s.mu.lock()
	defer s.mu.unlock()
	s.picked = &pick{id: id, picked: command.Picked, until: s.deps.Now().Add(rules.PickLifetime)}
	return &PickResult{Outcome: done(), SelectionID: id, DisplayPath: command.Picked.Root}, nil
}

// PickAnswer is what the native folder picker answered.
type PickAnswer string

// Picked is what the desktop measured at the pick. Root is canonical; it, the
// label and the identity are set where the answer is chosen.
type Picked struct {
	Answer      PickAnswer
	Root, Label string
	Identity    authority.RootIdentity
}

// pick is the one pending pick.
type pick struct {
	id     string
	picked Picked
	until  time.Time
}

// take consumes the pending pick, whatever the asked one is.
func (s *Service) take(id string) *Picked {
	s.mu.lock()
	defer s.mu.unlock()
	held := s.picked
	s.picked = nil
	if held == nil || held.id != id || rules.Expired(held.until, s.deps.Now()) {
		return nil
	}
	return &held.picked
}

const (
	PickChosen    PickAnswer = "chosen"
	PickCancelled PickAnswer = "cancelled"
	pickInvalid   PickAnswer = "invalid"
)

// refusal is why a pick names no folder, empty when it does.
func (p *Picked) refusal() string {
	switch {
	case p != nil && p.Answer == PickCancelled:
		return rules.CodeCancelled
	case p == nil || p.Answer != PickChosen || !authority.CanonicalPath(p.Root) || !rules.Measured(p.Identity):
		return rules.CodeSelection
	}
	return ""
}
