package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ViewQuery asks what the window says about the saved connection and about an
// unknown file mark.
type ViewQuery struct{}

// ViewResult is its answer. Check is empty where no mark is saved. Restoring
// says that Farol gives the saved connection back by itself: a run is about to,
// waits to, or checks the folder first.
type ViewResult struct {
	Check     connector.FolderCheck
	Restoring bool
}

// View answers from the saved document and what the last turn left, and waits
// for no run.
func (s *Service) View(ctx context.Context, _ ViewQuery) (*ViewResult, error) {
	held := s.deps.Records.Current(ctx)
	marked := held != nil && held.Flag("setup.computer.outcomeUnknown")
	s.mu.lock()
	defer s.mu.unlock()
	seen := &ViewResult{Restoring: s.intends()}
	switch {
	case !marked:
	case s.shown == "":
		seen.Check = connector.CheckingFolder
	default:
		seen.Check = s.shown
	}
	return seen, nil
}
