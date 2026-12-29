package authority

import "context"

// TakenQuery asks whether the reservation is held, and takes nothing.
type TakenQuery struct{}

// TakenResult says whether somebody holds it now.
type TakenResult struct{ Taken bool }

// Taken answers without waiting for the reservation.
func (s *Service) Taken(context.Context, TakenQuery) (*TakenResult, error) {
	return &TakenResult{Taken: s.taken()}, nil
}
