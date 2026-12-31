package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// IdentifyQuery asks which directory stands at a saved root.
type IdentifyQuery struct{ Root string }

// IdentifyResult is its answer. Unread: the root was not measured within the
// bound, so nothing was found out about it and there is no identity.
type IdentifyResult struct {
	Identity authority.RootIdentity
	Unread   bool
}

// Identify is the automatic resume's measurement of a saved root: bounded, and
// one account of what hangs with the commands. An error is the measurement's own
// failure. Unlike a command it ends with its caller, so that a Quit does not wait
// for it: the measurement decides nothing by itself.
func (s *Service) Identify(ctx context.Context, query IdentifyQuery) (*IdentifyResult, error) {
	waiting, stop := s.deps.WithTimeout(ctx, rules.ReadLimit)
	defer stop()
	identity, err := s.identity(ctx, waiting, query.Root)
	switch {
	case unread(err):
		return &IdentifyResult{Unread: true}, nil
	case err != nil:
		return nil, err
	}
	return &IdentifyResult{Identity: identity}, nil
}

// identity measures the directory at root within the bound.
func (s *Service) identity(ctx, bound context.Context, root string) (authority.RootIdentity, error) {
	return within(ctx, bound, s, root, func(context.Context) (authority.RootIdentity, error) { return s.deps.Roots.Identity(root) })
}
