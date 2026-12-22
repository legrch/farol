//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/profile"
)

// preservedInventory cannot be captured on this platform.
type preservedInventory struct{}

// capturePreserved is refused: the inventory is supported only on Darwin.
func capturePreserved(context.Context, profile.Binding, string, profile.Root) (*preservedInventory, error) {
	return nil, handoff.Refused
}

// Verify is refused: the inventory is supported only on Darwin.
func (*preservedInventory) Verify(context.Context, *store.RecoveryPreservation) error {
	return handoff.Refused
}

// preservedNamespaces is unsupported on this platform.
func preservedNamespaces(context.Context, profile.Root, profile.Root, profile.Root, int) error {
	return profile.Fail(profile.Unsupported)
}

// preserveNonempty is refused: preservation is supported only on Darwin.
func preserveNonempty(context.Context, store.PreservedRecoveryInput, store.PreservedRecoveryInspection, store.PreservedRechecks) (*Preservation, error) {
	return nil, archive.Refused
}
