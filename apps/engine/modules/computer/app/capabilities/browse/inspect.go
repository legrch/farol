package browse

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Inspect reads the physical access of one directory.
func (c *Capability) Inspect(ctx context.Context, scope capabilityport.FolderScope) (*capabilityport.FolderInspection, error) {
	reads, err := c.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.directory(ctx, directoryQuery{
		WorkspaceID:  scope.WorkspaceID,
		RelativePath: scope.RelativePath,
	}, true)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	inspection := &capabilityport.FolderInspection{
		Root:             measured(found),
		WritableByOthers: found.WritableByOthers,
	}
	if git := found.GitMetadata; git != nil {
		inspection.Git = &authority.GitMetadata{
			GitDirectory:    git.GitDirectory,
			CommonDirectory: git.CommonDirectory,
		}
	}
	return inspection, nil
}
