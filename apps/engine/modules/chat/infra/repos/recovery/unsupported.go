//go:build !darwin && !linux

package recovery

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/pkg/profile"
)

// RefusePending refuses every profile: the pending intent cannot be proven
// absent on this platform.
func RefusePending(profile.Binding) error {
	return domain.ErrHandoffRefused
}
