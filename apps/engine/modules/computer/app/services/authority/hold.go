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

// Hold also protects the end of a start after Quit. Callers admitting new work check the desktop.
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
