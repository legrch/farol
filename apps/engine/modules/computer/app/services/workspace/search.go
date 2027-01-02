package workspace

import (
	"context"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type SearchFilesQuery struct {
	Expected authority.Binding

	WorkspaceID  string
	RelativePath string
	Pattern      string
}

type SearchFilesResult struct {
	Matches       []workspace.Match
	ResultLimited bool
	ScanLimited   bool
	Unshown       folder.Unshown
}

// SearchFiles uses the selected operation's existing execution lease for both native
// admission and final disclosure. It publishes no transport or fallback route.
func (service *Service) SearchFiles(ctx context.Context, q SearchFilesQuery) (*SearchFilesResult, error) {
	s, err := service.take(ctx, q.Expected, authority.Search)
	if err != nil {
		return nil, err
	}
	if !workspace.ValidPattern(q.Pattern, workspace.UTF16Units) {
		return nil, authority.Fail("WORKSPACE_INVALID_REQUEST", "contract")
	}
	if err := s.withDiscovery(ctx, func(*authority.Participant, *authority.Approval) error { return nil }); err != nil {
		return nil, err
	}
	caller := s.caller(q.WorkspaceID, q.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.Search)
	if err != nil {
		return nil, err
	}
	result, err := s.workspace.Search(ctx, clientport.SearchParams{
		Workspace:    cloneDescriptor(admitted.descriptor),
		RelativePath: q.RelativePath,
		Pattern:      q.Pattern,
	})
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
	if !validSearchResult(result, q, admitted.descriptor) {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *SearchFilesResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &SearchFilesResult{
			Matches:       result.Matches,
			ResultLimited: result.ResultLimited,
			ScanLimited:   result.ScanLimited,
			Unshown:       result.Unshown,
		}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func validSearchResult(result *clientport.SearchResult, q SearchFilesQuery, d clientport.Descriptor) bool {
	if result == nil || result.Binding == nil || !validContextBinding(*result.Binding) || result.Binding.RelativePath != q.RelativePath || result.Binding.Root != d.Root || result.Binding.ApprovedRoot != d.ApprovedRoot || len(result.Matches) > workspace.MaxMatches {
		return false
	}
	for _, m := range result.Matches {
		if !workspace.ValidMatch(q.RelativePath, m.Path, m.Line, m.Text) {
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
