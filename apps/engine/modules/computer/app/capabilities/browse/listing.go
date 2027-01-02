package browse

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Listing reads one directory under the lease the caller brings, for the owner's
// listing on the desktop.
func (c *Capability) Listing(ctx context.Context, params capabilityport.ListingParams) (*capabilityport.DirectoryRead, error) {
	return c.under(params.Lease, c.d.Native.NativeFolders()).directory(ctx, directoryQuery{
		WorkspaceID:  params.WorkspaceID,
		RelativePath: params.RelativePath,
	}, false)
}
