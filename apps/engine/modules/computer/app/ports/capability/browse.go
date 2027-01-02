package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type ListingParams struct {
	Lease        CurrentOwnerApproval
	WorkspaceID  string
	RelativePath string
}

// DirectoryBrowser reads one approved folder for the owner under the lease its
// caller brings.
type DirectoryBrowser interface {
	// Ready reports a workspace on the disk to read.
	Ready() bool
	Listing(context.Context, ListingParams) (*DirectoryRead, error)
}

// DirectoryRead is one approved directory as it was read.
type DirectoryRead struct {
	WorkspaceID  string
	RelativePath string
	Root         string
	RootIdentity authority.RootIdentity
	// WritableByOthers marks a root that other local users can write to (D49).
	WritableByOthers bool
	Entries          []string
	Truncated        bool
	// GitMetadata is what a verification of the workspace root approves. Only
	// an inspection of that root reads it.
	GitMetadata *authority.GitMetadata
}
