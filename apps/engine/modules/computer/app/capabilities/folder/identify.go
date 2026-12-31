package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Identify is the automatic resume's measurement of a saved root: bounded, and
// one account of what hangs with the commands. An error is the measurement's own
// failure. Unlike a command it ends with its caller, so that a Quit does not wait
// for it: the measurement decides nothing by itself.
func (s *Capability) Identify(ctx context.Context, root string) (identity authority.RootIdentity, notRead bool, err error) {
	waiting, stop := s.deps.WithTimeout(ctx, rules.ReadLimit)
	defer stop()
	found, err := s.identity(ctx, waiting, root)
	switch {
	case unread(err):
		return identity, true, nil
	case err != nil:
		return identity, false, err
	}
	return found, false, nil
}
