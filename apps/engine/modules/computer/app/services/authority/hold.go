package authority

import (
	"context"
	"errors"
)

// HoldCommand asks for the reservation.
type HoldCommand struct{ Holder Holder }

// HoldResult carries the release of a reservation that was free; Release is nil
// where it was held, and Held says by whom.
type HoldResult struct {
	Release func()
	Held
}

// Hold takes the reservation without waiting for it. It does not refuse over a
// closed desktop: an update that a Quit applies is held after that Quit, and a
// start's end is recorded after it. Whoever admits new work under a hold asks
// the desktop itself.
func (s *Service) Hold(_ context.Context, command HoldCommand) (*HoldResult, error) {
	switch command.Holder {
	case AuthorityChange, ConnectorStart:
	default:
		return &HoldResult{}, errHolder
	}
	release, held := s.try(command.Holder, "")
	return &HoldResult{Release: release, Held: held}, nil
}

// errHolder refuses a hold for neither of the two holders.
var errHolder = errors.New("no such holder of the authority")
