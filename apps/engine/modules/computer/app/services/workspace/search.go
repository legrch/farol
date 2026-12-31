package workspace

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type SearchQuery struct {
	WorkspaceID, RelativePath, Pattern string
}

type SearchResult struct {
	Matches                    []SearchMatch
	ResultLimited, ScanLimited bool
	Unshown                    folder.Unshown
}

// Search uses the selected operation's existing execution lease for both native
// admission and final disclosure. It publishes no transport or fallback route.
func (s leased) Search(ctx context.Context, request SearchQuery) (*SearchResult, error) {
	if !workspace.ValidPattern(request.Pattern, workspace.UTF16Units) {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "contract")
	}
	if err := s.withDiscovery(ctx, func(*authority.Participant, *authority.Approval) error { return nil }); err != nil {
		return nil, err
	}
	caller := s.caller(request.WorkspaceID, request.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.Search)
	if err != nil {
		return nil, err
	}
	result, err := s.workspace.Search(ctx, client.SearchRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath, Pattern: request.Pattern})
	if err != nil {
		return nil, nativeFailure(err)
	}
	// Seal the adapter's response before another authority callback. A store
	// callback cannot replace already-validated matches through shared slices.
	if result != nil {
		independent := *result
		independent.Matches = slices.Clone(result.Matches)
		if result.Binding != nil {
			binding := *result.Binding
			independent.Binding = &binding
		}
		result = &independent
	}
	if !validSearchResult(result, request, admitted.descriptor) {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *SearchResult
	err = s.disclose(ctx, caller, *admitted, func() {
		matches := make([]SearchMatch, len(result.Matches))
		for i, m := range result.Matches {
			matches[i] = SearchMatch{Path: m.Path, Line: m.Line, Text: m.Text, Truncated: m.Truncated}
		}
		response = &SearchResult{Matches: matches, ResultLimited: result.ResultLimited, ScanLimited: result.ScanLimited, Unshown: result.Unshown}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

type SearchMatch struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

func validSearchResult(result *client.SearchResponse, request SearchQuery, d client.Descriptor) bool {
	if result == nil || result.Binding == nil || !validContextBinding(*result.Binding) || result.Binding.RelativePath != request.RelativePath || result.Binding.Root != d.Root || result.Binding.ApprovedRoot != d.ApprovedRoot || len(result.Matches) > workspace.MaxMatches {
		return false
	}
	for _, m := range result.Matches {
		if !workspace.ValidMatch(request.RelativePath, m.Path, m.Line, m.Text) {
			return false
		}
		absolute, valid := authority.Target(d.Root, m.Path)
		if !valid {
			return false
		}
		if d.ExactFilePaths != nil && !slices.Contains(d.ExactFilePaths, m.Path) {
			return false
		}
		for _, denied := range d.DeniedPaths {
			target, valid := authority.Target(d.Root, denied)
			if !valid || authority.ComparableWithin(target, absolute) {
				return false
			}
		}
	}
	return true
}
