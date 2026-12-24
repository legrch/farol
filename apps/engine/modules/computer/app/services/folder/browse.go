package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// verified is a folder usable now: the Computer step verified it at this
// generation and it carries the identity that verification bound. The code is
// empty where it is.
func (s *Service) verified(ctx context.Context, workspaceID string) (snapshot.Workspace, settings.State, string) {
	state, shown := s.state(ctx)
	w := find(state, workspaceID)
	if !shown || w == nil {
		return snapshot.Workspace{}, state, rules.CodeNotFound
	}
	step := state.Step.Verified
	if step == nil || step.WorkspaceID == nil || *step.WorkspaceID != workspaceID ||
		step.ConfigRevision != state.Computer.Generation || w.RootIdentity == nil {
		return snapshot.Workspace{}, state, rules.CodeUnverified
	}
	return *w, state, ""
}

// ListQuery lists one directory of a verified folder.
type ListQuery struct{ WorkspaceID, RelativePath string }

// ListResult is the listing.
type ListResult struct {
	Outcome
	Entries   []string
	Truncated bool
}

// List is bound by path and generation: device and inode are diagnostic only, so
// what the read measured is not compared with the saved pair.
func (s *Service) List(ctx context.Context, query ListQuery) (*ListResult, error) {
	refuse := func(code string) (*ListResult, error) { return &ListResult{Outcome: refused(code)}, nil }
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
		return refuse(rules.Reads.Code(cause(err)))
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root.Path != w.Root || !shown || current.Computer.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	return &ListResult{Outcome: done(), Entries: found.Entries, Truncated: found.Truncated}, nil
}

// SearchQuery searches a verified folder.
type SearchQuery struct{ WorkspaceID, RelativePath, Pattern string }

// SearchResult is the bounded matches.
type SearchResult struct {
	Outcome
	Matches                    []capability.FolderMatch
	ResultLimited, ScanLimited bool
}

// Search is bound by path and generation, as List is.
func (s *Service) Search(ctx context.Context, query SearchQuery) (*SearchResult, error) {
	refuse := func(code string) (*SearchResult, error) { return &SearchResult{Outcome: refused(code)}, nil }
	w, state, code := s.verified(ctx, query.WorkspaceID)
	if code != "" {
		return refuse(code)
	}
	generation := state.Computer.Generation
	scope := capability.FolderScope{Generation: generation, WorkspaceID: w.WorkspaceID,
		RelativePath: query.RelativePath, Pattern: query.Pattern}
	waiting, stop := s.readBound(ctx)
	defer stop()
	found, err := within(ctx, waiting, s, w.Root, func(ctx context.Context) (*capability.FolderMatches, error) {
		return s.deps.Browser.Search(ctx, scope)
	})
	if err != nil {
		return refuse(rules.Reads.Code(disclosed(err)))
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root.Path != w.Root || !shown || current.Computer.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	return &SearchResult{Outcome: done(), Matches: found.Matches, ResultLimited: found.ResultLimited, ScanLimited: found.ScanLimited}, nil
}
