package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// ListQuery lists one directory of a verified folder.
type ListQuery struct{ WorkspaceID, RelativePath string }

// ListResult is the listing.
type ListResult struct {
	connector.Outcome
	Entries   []string
	Truncated bool
}

// List is bound by path and generation: device and inode are diagnostic only, so
// what the read measured is not compared with the saved pair.
func (s *Service) List(ctx context.Context, query ListQuery) (*ListResult, error) {
	refuse := func(code string) (*ListResult, error) { return &ListResult{Outcome: connector.Declined(code)}, nil }
	w, state, code := s.verified(ctx, query.WorkspaceID)
	if code != "" {
		return refuse(code)
	}
	generation := state.Computer.Generation
	scope := capability.FolderScope{Generation: generation, WorkspaceID: w.WorkspaceID, RelativePath: query.RelativePath}
	waiting, stop := s.readBound(ctx)
	defer stop()
	found, err := within(ctx, waiting, s, w.Root, func(ctx context.Context) (*capability.FolderListing, error) {
		return s.deps.Browser.List(ctx, scope)
	})
	if err != nil {
		return refuse(rules.Reads.Code(rules.Cause(err)))
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root.Path != w.Root || !shown || current.Computer.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	return &ListResult{Outcome: connector.Succeeded(), Entries: found.Entries, Truncated: found.Truncated}, nil
}
