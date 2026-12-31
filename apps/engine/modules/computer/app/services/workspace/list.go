package workspace

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

type ListQuery struct {
	WorkspaceID, RelativePath string
}

type ListResult struct {
	Entries   []string
	Truncated bool
	Unshown   folder.Unshown
}

func (s leased) List(ctx context.Context, request ListQuery) (*ListResult, error) {
	caller := s.caller(request.WorkspaceID, request.RelativePath)
	admitted, err := s.admit(ctx, caller, authority.List)
	if err != nil {
		return nil, err
	}
	result, err := s.workspace.List(ctx, client.ListRequest{Workspace: cloneDescriptor(admitted.descriptor), RelativePath: request.RelativePath})
	if err != nil {
		return nil, nativeFailure(err)
	}
	if result == nil {
		return nil, authority.Fail("WORKSPACE_HELPER_FAILED", "native-workspace")
	}
	var response *ListResult
	err = s.disclose(ctx, caller, *admitted, func() {
		response = &ListResult{Entries: slices.Clone(result.Entries), Truncated: result.Truncated, Unshown: result.Unshown}
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
