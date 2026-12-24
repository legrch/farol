package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// HistoryReadScope describes the current local reader. Its backend is the live
// successor, distinct from each original retained turn's backend and identity.
type HistoryReadScope struct{ ProfileID, BackendGeneration, OwnerID string }

// HistoryReadAuthority belongs to trusted composition. Native root metadata,
// old approval/admission, result IDs and a valid publication are not authority.
// The Desktop adapter may authorize only its current selected profile owner;
// it grants no workspace IO, model disclosure, Send, ACK, Follow or live handle.
type HistoryReadAuthority interface {
	AdmitHistoryRead(context.Context) (HistoryReadLease, error)
}

// WithCurrent calls inspect once under the current reader's gate, with no IO or
// owner reentry in the callback. A lease pins the original activation/lifetime;
// revoke/reactivate cannot make an old lease current. The service rechecks this
// same lease after every external read and before exposing retained content.
type HistoryReadLease interface {
	WithCurrent(context.Context, func(HistoryReadScope) error) error
}

// HistoryPredecessorView is verified original completion metadata plus the
// current local read scope. It contains no payload, live handle or Send grant.
// Copying this value preserves provenance only, never current read authority.
type HistoryPredecessorView struct {
	Binding                                                     turn.TurnBinding
	ResultID                                                    string
	ProviderConversationID, ProviderUserTurnID, ProviderReplyID string
	Requested                                                   selection.Selection
	Observed                                                    selection.Facts
	Evidence                                                    selection.Evidence
	CurrentScope                                                HistoryReadScope
}

// HistoryPredecessor is an opaque read witness minted by the handoff owner
// after exact latest-ancestor selection and durable-result verification. It is
// not Send, admission, Follow or ACK authority. A view cannot mint a witness.
// WithCurrent calls inspect exactly once on success under the handoff and
// original reader gates, in that order, and rechecks before returning. inspect
// must be synchronous, perform no IO/effects and never reenter either owner.
// An error, including a late withdrawal, grants no current-use authority even
// if inspect ran. Revocation/reactivation cannot renew the captured lease.
type HistoryPredecessor interface {
	WithCurrent(context.Context, func(HistoryPredecessorView) error) error
}
