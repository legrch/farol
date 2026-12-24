package browse

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type InspectRequest struct{ WorkspaceID, RelativePath string }
type InspectResponse struct {
	WorkspaceID, RelativePath string
	Root                      Root
	// WritableByOthers marks a root that other local users can write to.
	WritableByOthers bool
	// GitMetadata is what a verification of the root approves; nil is nothing.
	GitMetadata *GitMetadata
}

// GitMetadata is where Git keeps the repository of the inspected root.
type GitMetadata struct{ GitDirectory, CommonDirectory string }

// WritableFlag is the wire form of WritableByOthers: nil unless true, so an
// absent field means "no warning". Safe on a nil receiver.
func (r *InspectResponse) WritableFlag() *bool {
	if r == nil || !r.WritableByOthers {
		return nil
	}
	writable := true
	return &writable
}

func (c *Contract) Inspect(ctx context.Context, request InspectRequest) (*InspectResponse, error) {
	if c == nil || c.service == nil {
		return nil, failure(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
	}
	out, err := c.service.Inspect(ctx, app.InspectQuery{WorkspaceID: request.WorkspaceID, RelativePath: request.RelativePath})
	if err != nil {
		return nil, failure(err)
	}
	if out == nil {
		return nil, failure(nil)
	}
	response := &InspectResponse{WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath,
		Root: Root{Path: out.Root.Path, Device: out.Root.Device, Inode: out.Root.Inode}, WritableByOthers: out.WritableByOthers}
	if found := out.GitMetadata; found != nil {
		response.GitMetadata = &GitMetadata{GitDirectory: found.GitDirectory, CommonDirectory: found.CommonDirectory}
	}
	return response, nil
}
