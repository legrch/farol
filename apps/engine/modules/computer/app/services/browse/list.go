package browse

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ListQuery reads one approved directory under the publication its caller holds;
// it changes no state.
type ListQuery struct {
	Publication               wire.Publication
	WorkspaceID, RelativePath string
}

// ListResult is what the directory holds.
type ListResult struct {
	WorkspaceID, RelativePath string
	Root                      string
	RootIdentity              authority.RootIdentity
	// WritableByOthers marks a root that other local users can write to (D49).
	WritableByOthers bool
	Entries          []string
	Truncated        bool
}

// List refreshes the approval, then takes the lease of the publication, then
// reads under it. A root without a workspace renews nothing. An ended call is the
// renewal's to refuse. A failure of the renewal or of the lease comes back as it
// is, any other as Unread.
func (s *Service) List(ctx context.Context, q ListQuery) (*ListResult, error) {
	if !s.d.Folders.Ready() {
		return nil, &Unread{Cause: browsing.Unavailable()}
	}
	if err := s.d.Renew(ctx); err != nil {
		return nil, err
	}
	current, err := s.d.Lease(ctx, q.Publication)
	if err != nil {
		return nil, err
	}
	out, err := s.d.Folders.Listing(ctx, current, q.WorkspaceID, q.RelativePath)
	if err != nil {
		return nil, &Unread{Cause: err}
	}
	return &ListResult{WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath, Root: out.Root, RootIdentity: out.RootIdentity,
		WritableByOthers: out.WritableByOthers, Entries: out.Entries, Truncated: out.Truncated}, nil
}

// Unread is a failure of the reading itself: the root was asked before it and is
// known. It does not unwrap, so nobody takes its cause for one of the root.
type Unread struct{ Cause error }

func (u *Unread) Error() string {
	return "the folder was not read: " + u.Cause.Error()
}
