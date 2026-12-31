package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// View answers from the saved document and what the last turn left, and waits
// for no run.
func (s *Capability) View(ctx context.Context) (check connector.FolderCheck, restoring bool) {
	held := s.deps.Records.Current(ctx)
	marked := held != nil && held.Flag("setup.computer.outcomeUnknown")
	s.mu.lock()
	defer s.mu.unlock()
	restoring = s.intends()
	switch {
	case !marked:
	case s.shown == "":
		check = connector.CheckingFolder
	default:
		check = s.shown
	}
	return check, restoring
}
