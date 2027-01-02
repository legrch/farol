package folder

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Identify is the automatic resume's measurement of a saved root: bounded, and
// one account of what hangs with the commands. An error is the measurement's own
// failure. Unlike a command it ends with its caller, so that a Quit does not wait
// for it: the measurement decides nothing by itself.
func (s *Capability) Identify(ctx context.Context, root string) (*capabilityport.IdentifyResult, error) {
	waiting, stop := s.deps.Deadlines.WithTimeout(ctx, folder.ReadLimit)
	defer stop()
	found, err := s.identity(ctx, waiting, root)
	switch {
	case unread(err):
		return &capabilityport.IdentifyResult{
			Unread: true,
		}, nil
	case err != nil:
		return nil, err
	}
	return &capabilityport.IdentifyResult{
		Identity: found,
	}, nil
}
