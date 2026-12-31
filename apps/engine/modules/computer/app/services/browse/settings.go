package browse

import (
	"context"

	browsing "github.com/legrch/farol/apps/engine/modules/computer/domain/browse"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// SettingsListQuery reads one approved directory under the publication its
// caller holds.
type SettingsListQuery struct {
	Publication wire.Publication
	ListQuery
}

// List refreshes the approval, then takes the lease of the publication, then
// reads under it. A root without a workspace renews nothing. An ended call is the
// renewal's to refuse. A failure of the renewal or of the lease comes back as it
// is, any other as Unread.
func (s *Settings) List(ctx context.Context, q SettingsListQuery) (*ListResult, error) {
	native := s.d.Native()
	if native == nil {
		return nil, &Unread{Cause: browsing.Unavailable()}
	}
	if err := s.d.Renew(ctx); err != nil {
		return nil, err
	}
	current, err := s.d.Lease(ctx, q.Publication)
	if err != nil {
		return nil, err
	}
	out, err := New(current, native, s.d.Clock()).List(ctx, q.ListQuery)
	if err != nil {
		return nil, &Unread{Cause: err}
	}
	return out, nil
}

// SettingsDependencies are the parts of one root as it holds them when a call
// reads them.
type SettingsDependencies struct {
	// Native is the workspace on the disk, nil where the root has none.
	Native func() store.Folders
	// Renew refreshes the current approval. It alone knows whether the root is
	// unknown.
	Renew func(context.Context) error
	// Lease takes the approval of exactly one publication.
	Lease func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error)
	Clock func() port.Clock
}

// Settings is the owner's listing of a folder under a publication. It creates no
// Chat or Task admission.
type Settings struct{ d SettingsDependencies }

// NewSettings returns the listing over d.
func NewSettings(d SettingsDependencies) *Settings { return &Settings{d: d} }

// Unread is a failure of the reading itself: the root was asked before it and is
// known. It does not unwrap, so nobody takes its cause for one of the root.
type Unread struct{ Cause error }

func (u *Unread) Error() string { return "the folder was not read: " + u.Cause.Error() }
