//go:build !darwin && !linux

package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// Namespaces is unsupported on this platform.
func Namespaces(context.Context, profile.Root, profile.Root, profile.Root, int) error {
	return profile.Fail(profile.Unsupported)
}

// WithTask is unsupported on this platform.
func WithTask(context.Context, profile.Root, func() error) error {
	return profile.Fail(profile.Unsupported)
}

// Verify is refused: preservation is supported on Darwin, and on Linux as a
// test target.
func Verify(context.Context, profile.Binding, profile.Root, profile.Root, *Preservation) error {
	return handoff.Refused
}

// RefusePending refuses every profile: the pending intent cannot be proven
// absent on this platform.
func RefusePending(profile.Binding) error { return handoff.Refused }

// pending is refused: a prepared recovery is inspected on Darwin, and on Linux
// as a test target.
func pending(recovery.PreparedEmptyInput) (File, error) { return File{}, handoff.Refused }

// archived is refused: a prepared recovery is inspected on Darwin, and on Linux
// as a test target.
func archived(context.Context, recovery.PreparedEmptyInput, capability.HandoffRules) (map[string]File, error) {
	return nil, handoff.Refused
}

// preserve is refused: preservation is supported on Darwin, and on Linux as a
// test target.
func preserve(context.Context, recovery.EmptyRecoveryInput, recovery.EmptyRecoveryInspection, store.RecoveryRechecks) (*Preservation, error) {
	return nil, handoff.Refused
}

// preservedInventory cannot be captured on this platform.
type preservedInventory struct{}

// capturePreserved is refused: the inventory is supported on Darwin, and on
// Linux as a test target.
func capturePreserved(context.Context, profile.Binding, string, profile.Root) (*preservedInventory, error) {
	return nil, handoff.Refused
}

// Verify is refused: the inventory is supported on Darwin, and on Linux as a
// test target.
func (*preservedInventory) Verify(context.Context, *store.RecoveryPreservation) error {
	return handoff.Refused
}

// preservedNamespaces is unsupported on this platform.
func preservedNamespaces(context.Context, profile.Root, profile.Root, profile.Root, int) error {
	return profile.Fail(profile.Unsupported)
}

// preserveNonempty is refused: preservation is supported on Darwin, and on
// Linux as a test target.
func preserveNonempty(context.Context, recovery.PreservedRecoveryInput, recovery.PreservedRecoveryInspection, store.PreservedRechecks) (*Preservation, error) {
	return nil, recovery.Refused
}
