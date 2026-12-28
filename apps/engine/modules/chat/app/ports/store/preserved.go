package store

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// PreservedSnapshot is the captured inventory of a preserved profile's root,
// its prior archives, its metadata and its Chat. Verify requires it unchanged;
// after a preservation, with the Chat relocated to the archive.
type PreservedSnapshot interface {
	Verify(ctx context.Context, preserved *RecoveryPreservation) error
}

// PreservedInventory captures the preserved profile's inventory and inspects
// the exact namespaces of its three roots.
type PreservedInventory interface {
	Capture(ctx context.Context, profile recovery.RecoveryProfile, operationID string, chat recovery.RecoveryRoot) (PreservedSnapshot, error)
	Namespaces(ctx context.Context, computer, chat, task recovery.RecoveryRoot, steps int) error
}

// PreservedRechecks re-verifies each held original claim and the original
// inventory; Started records that the first preservation effect is about to
// begin.
type PreservedRechecks struct {
	Handoff, Lifecycle, Results, Original func() error
	Started                               func()
}

// PreservedArchive preserves a nonempty Chat and verifies the preserved
// evidence.
type PreservedArchive interface {
	Preserve(ctx context.Context, in recovery.PreservedRecoveryInput, v recovery.PreservedRecoveryInspection, rechecks PreservedRechecks) (*RecoveryPreservation, error)
	Verify(ctx context.Context, profile recovery.RecoveryProfile, computer, task recovery.RecoveryRoot, p *RecoveryPreservation) error
}
