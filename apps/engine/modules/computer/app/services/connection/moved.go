package connection

import "context"

// MovedCommand says that what the window shows about a file mark moved.
type MovedCommand struct{}

// MovedResult is its answer.
type MovedResult struct{}

// Moved ends the waits. It never blocks and asks nothing.
func (s *Service) Moved(context.Context, MovedCommand) (*MovedResult, error) {
	s.move()
	return &MovedResult{}, nil
}
