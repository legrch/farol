package browse

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Listing reads one directory under the lease the caller brings, for the owner's
// listing on the desktop.
func (c *Capability) Listing(ctx context.Context, lease capabilityport.CurrentOwnerApproval, workspaceID, relativePath string) (*capabilityport.DirectoryRead, error) {
	return c.under(lease, c.d.Native()).directory(ctx, directoryQuery{
		WorkspaceID:  workspaceID,
		RelativePath: relativePath,
	}, false)
}
