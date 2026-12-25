package authority

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Holder is what holds the reservation: a change of the authority or a
// connector start. When two interleave exactly one proceeds, so that neither
// starts carrying the authority the other is about to replace.
type Holder string

const (
	AuthorityChange Holder = "authority-change"
	ConnectorStart  Holder = "connector-start"
)

// Held names who holds the reservation that was asked for and, for a change,
// its command.
type Held struct {
	HeldBy  Holder
	Running admission.Command
}

// HoldCommand asks for the reservation.
type HoldCommand struct{ Holder Holder }

// HoldResult carries the release of a reservation that was free; Release is nil
// where it was held, and Held says by whom.
type HoldResult struct {
	Release func()
	Held
}

// ErrHolder refuses a hold for neither of the two holders.
var ErrHolder = errors.New("no such holder of the authority")

// Hold takes the reservation without waiting for it. It does not refuse over a
// closed desktop: an update that a Quit applies is held after that Quit, and a
// start's end is recorded after it. Whoever admits new work under a hold asks
// the desktop itself.
func (s *Service) Hold(_ context.Context, command HoldCommand) (*HoldResult, error) {
	switch command.Holder {
	case AuthorityChange, ConnectorStart:
	default:
		return &HoldResult{}, ErrHolder
	}
	release, held := s.try(command.Holder, "")
	return &HoldResult{Release: release, Held: held}, nil
}

// TakenQuery asks whether the reservation is held, and takes nothing.
type TakenQuery struct{}

// TakenResult says whether somebody holds it now.
type TakenResult struct{ Taken bool }

// Taken answers without waiting for the reservation.
func (s *Service) Taken(context.Context, TakenQuery) (*TakenResult, error) {
	return &TakenResult{Taken: s.taken()}, nil
}

func (s *Service) taken() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return s.current != 0
}

// try takes the reservation where it is free.
func (s *Service) try(holder Holder, command admission.Command) (func(), Held) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.current != 0 {
		return nil, Held{HeldBy: s.holder, Running: s.running}
	}
	s.holds++
	token := s.holds
	s.current, s.holder, s.running = token, holder, command
	// The release of this hold alone: it clears no other.
	return func() {
		s.mu.lock()
		defer s.mu.unlock()
		if s.current != token {
			return
		}
		s.current, s.holder, s.running = 0, "", ""
	}, Held{}
}
