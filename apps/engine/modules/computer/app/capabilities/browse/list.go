package browse

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// List reads one directory.
func (c *Capability) List(ctx context.Context, scope capability.FolderScope) (*capability.FolderListing, error) {
	reads, err := c.open(ctx, scope)
	if err != nil {
		return nil, err
	}
	found, err := reads.directory(ctx, directoryQuery{WorkspaceID: scope.WorkspaceID, RelativePath: scope.RelativePath}, false)
	if err != nil || found == nil {
		return nil, unread(err)
	}
	if !asked(scope, found.WorkspaceID, found.RelativePath) {
		return nil, crossed
	}
	return &capability.FolderListing{Root: measured(found), Entries: slices.Clone(found.Entries), Truncated: found.Truncated}, nil
}
