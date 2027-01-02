package resume

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// View answers from the saved document and what the last turn left, and waits
// for no run.
func (s *Capability) View(ctx context.Context) *capabilityport.ViewResult {
	held := s.deps.Records.Current(ctx)
	marked := held != nil && held.Flag("setup.computer.outcomeUnknown")
	s.mu.Lock()
	defer s.mu.Unlock()
	restoring := s.intends()
	var check connector.FolderCheck
	switch {
	case !marked:
	case s.shown == "":
		check = connector.CheckingFolder
	default:
		check = s.shown
	}
	return &capabilityport.ViewResult{
		Check:     check,
		Restoring: restoring,
	}
}
