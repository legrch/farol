package route

import "context"

type InspectQuery struct{ Thread string }

type InspectResult struct {
	// Held: the thread's private context is in use. Epoch numbers its latest
	// page turn, which a Cancel names. Active counts the turns holding a slot.
	Held   bool
	Epoch  uint64
	Active int
}

// Inspect reads what the owner knows of one thread.
func (s *Service) Inspect(_ context.Context, query InspectQuery) (*InspectResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	return &InspectResult{s.route.Held(query.Thread), s.route.Epoch(query.Thread), s.route.Active()}, nil
}
