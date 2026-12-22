//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// preserve is refused: preservation is supported only on Darwin.
func preserve(context.Context, store.EmptyRecoveryInput, store.EmptyRecoveryInspection, store.RecoveryRechecks) (*Preservation, error) {
	return nil, handoff.Refused
}
