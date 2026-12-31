package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// SearchQuery searches a verified folder.
type SearchQuery struct{ WorkspaceID, RelativePath, Pattern string }

// SearchResult is the bounded matches.
type SearchResult struct {
	connector.Outcome
	Matches                    []rules.Match
	ResultLimited, ScanLimited bool
}

// Search is bound by path and generation, as List is.
func (s *Service) Search(ctx context.Context, query SearchQuery) (*SearchResult, error) {
	refuse := func(code string) (*SearchResult, error) { return &SearchResult{Outcome: connector.Declined(code)}, nil }
	w, state, code := s.verified(ctx, query.WorkspaceID)
	if code != "" {
		return refuse(code)
	}
	generation := state.Computer.Generation
	scope := capability.FolderScope{Generation: generation, WorkspaceID: w.WorkspaceID,
		RelativePath: query.RelativePath, Pattern: query.Pattern}
	waiting, stop := s.readBound(ctx)
	defer stop()
	var found *capability.FolderMatches
	err := s.deps.Folders.Read(ctx, waiting, w.Root, func(ctx context.Context) (failed error) {
		found, failed = s.deps.Browser.Search(ctx, scope)
		return failed
	})
	if err != nil {
		return refuse(rules.Reads.Code(rules.Disclosed(err)))
	}
	current, shown := s.state(ctx)
	if found == nil || found.Root.Path != w.Root || !shown || current.Computer.Generation != generation {
		return refuse(rules.CodeRootChanged)
	}
	return &SearchResult{Outcome: connector.Succeeded(), Matches: found.Matches, ResultLimited: found.ResultLimited, ScanLimited: found.ScanLimited}, nil
}
