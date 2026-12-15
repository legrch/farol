//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/pkg/profile"
)

// Verify is refused: preservation is supported only on Darwin.
func Verify(context.Context, profile.Binding, profile.Root, profile.Root, *Preservation) error {
	return handoff.Refused
}

// RefusePending refuses every profile: the pending intent cannot be proven
// absent on this platform.
func RefusePending(profile.Binding) error { return handoff.Refused }
