package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

type WithSnapshotParams struct {
	ParticipantID string
	Inspect       func(authority.Snapshot) error
}

// AccessRepository serializes the callback with every grant/approval mutation.
// It calls Inspect exactly once while the snapshot remains current, and passes
// independent values. Inspect is synchronous and must not modify/reenter this
// repository. Only MutateParams.WithPublication may run one workspace-parent
// mkdir or final file publication/verification/guarded undo inside Inspect;
// other IO stays outside.
// Disclosure admission and response construction finish
// inside Inspect; a later revocation does not retract already admitted bytes.
// An unavailable store returns a classified failure; it never looks absent.
type AccessRepository interface {
	WithSnapshot(context.Context, WithSnapshotParams) error
}
