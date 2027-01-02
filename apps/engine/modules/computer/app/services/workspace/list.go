package workspace

import (
	"context"
	"slices"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

type ListEntriesQuery struct {
	Expected authority.Binding

	WorkspaceID  string
	RelativePath string
}

type ListEntriesResult struct {
	Entries   []string
	Truncated bool
	Unshown   folder.Unshown
}

func (service *Service) ListEntries(ctx context.Context, q ListEntriesQuery) (*ListEntriesResult, error) {
	s, err := service.take(ctx, q.Expected, authority.List)
	if err != nil {
		return nil, err
	}
	caller := s.caller(q.WorkspaceID, q.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.List)
	if err != nil {
		return nil, err
	}
	result, err := s.workspace.List(ctx, clientport.ListParams{
		Workspace:    cloneDescriptor(admitted.descriptor),
		RelativePath: q.RelativePath,
	})
	if err != nil {
		return nil, nativeFailure(err)
	}
	if result == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *ListEntriesResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &ListEntriesResult{
			Entries:   slices.Clone(result.Entries),
			Truncated: result.Truncated,
			Unshown:   result.Unshown,
		}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
