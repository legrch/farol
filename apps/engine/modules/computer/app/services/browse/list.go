package browse

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// ListFolderCommand asks to renew the approval and list a directory under the held publication.
type ListFolderCommand struct {
	Publication  identity.Publication
	WorkspaceID  string
	RelativePath string
}

// ListFolderResult is what the directory holds.
type ListFolderResult struct {
	WorkspaceID  string
	RelativePath string
	Root         string
	RootIdentity authority.RootIdentity
	// WritableByOthers marks a root that other local users can write to (D49).
	WritableByOthers bool
	Entries          []string
	Truncated        bool
}

// ListFolder refreshes the approval, then takes the lease of the publication, then
// reads under it. A root without a workspace renews nothing. An ended call is the
// renewal's to refuse. A failure of the renewal or of the lease comes back as it
// is, any other as Unread.
func (s *Service) ListFolder(ctx context.Context, cmd ListFolderCommand) (*ListFolderResult, error) {
	if !s.d.Folders.Ready() {
		return nil, &Unread{Cause: browse.Unavailable()}
	}
	if err := s.d.Renew.Refresh(ctx); err != nil {
		return nil, err
	}
	current, err := s.d.Lease.Lease(ctx, cmd.Publication)
	if err != nil {
		return nil, err
	}
	out, err := s.d.Folders.Listing(ctx, capabilityport.ListingParams{
		Lease:        current,
		WorkspaceID:  cmd.WorkspaceID,
		RelativePath: cmd.RelativePath,
	})
	if err != nil {
		return nil, &Unread{Cause: err}
	}
	return &ListFolderResult{
		WorkspaceID:      out.WorkspaceID,
		RelativePath:     out.RelativePath,
		Root:             out.Root,
		RootIdentity:     out.RootIdentity,
		WritableByOthers: out.WritableByOthers,
		Entries:          out.Entries,
		Truncated:        out.Truncated,
	}, nil
}

// Unread is a failure of the reading itself: the root was asked before it and is
// known. It does not unwrap, so nobody takes its cause for one of the root.
type Unread struct {
	Cause error
}

func (u *Unread) Error() string {
	return "the folder was not read: " + u.Cause.Error()
}
