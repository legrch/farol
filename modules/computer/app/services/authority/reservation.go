package authority

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/admission"
)

// Holder is what holds the reservation: a change of the authority, a connector
// start or an Agent admission. When two interleave exactly one proceeds, so
// that neither starts carrying the authority the other is about to replace.
type Holder string

const (
	AuthorityChange Holder = "authority-change"
	ConnectorStart  Holder = "connector-start"
	AgentAdmission  Holder = "agent-admission"
)

// Held names who holds the reservation that was asked for and, for a change,
// its command.
type Held struct {
	HeldBy  Holder
	Running admission.Command
}

// HoldCommand asks for the reservation for a start or an admission.
type HoldCommand struct{ Holder Holder }

// HoldResult carries the release of a reservation that was free; Release is nil
// where it was held, and Held says by whom.
type HoldResult struct {
	Release func()
	Held
}

// Hold takes the reservation without waiting for it.
func (s *Service) Hold(_ context.Context, command HoldCommand) (*HoldResult, error) {
	release, held := s.try(command.Holder, "")
	return &HoldResult{Release: release, Held: held}, nil
}

// try takes the reservation where it is free.
func (s *Service) try(holder Holder, command admission.Command) (func(), Held) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.holder != "" {
		return nil, Held{HeldBy: s.holder, Running: s.running}
	}
	s.holder, s.running = holder, command
	// The release of this hold alone: a second call releases nothing.
	released := false
	return func() {
		s.mu.lock()
		defer s.mu.unlock()
		if !released {
			released, s.holder, s.running = true, "", ""
		}
	}, Held{}
}
