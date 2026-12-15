//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// preserve is refused: preservation is supported only on Darwin.
func preserve(context.Context, port.EmptyRecoveryInput, port.EmptyRecoveryInspection, port.RecoveryRechecks) (*Preservation, error) {
	return nil, handoff.Refused
}
