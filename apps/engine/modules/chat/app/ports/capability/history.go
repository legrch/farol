package capability

import "context"

// HistoryReadScope describes the current local reader. Its backend is the live
// successor, distinct from each original retained turn's backend and identity.
type HistoryReadScope struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
}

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
