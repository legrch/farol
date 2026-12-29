package turn

import "context"

type CountQuery struct{}

// CountResult counts the retained turns and the operations spent.
type CountResult struct{ Retained, Claimed int }

func (s *Service) Count(context.Context, CountQuery) (*CountResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	return &CountResult{Retained: len(s.entries), Claimed: s.used.Len()}, nil
}
