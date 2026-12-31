package browse

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Listing reads one directory under the lease the caller brings, for the owner's
// listing on the desktop.
func (c *Capability) Listing(ctx context.Context, lease capability.CurrentOwnerApproval, workspaceID, relativePath string) (*capability.DirectoryRead, error) {
	return c.under(lease, c.d.Native()).directory(ctx, directoryQuery{WorkspaceID: workspaceID, RelativePath: relativePath}, false)
}
