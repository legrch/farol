//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// pending is refused: a prepared recovery is inspected only on Darwin.
func pending(store.PreparedEmptyInput) (File, error) { return File{}, handoff.Refused }

// archived is refused: a prepared recovery is inspected only on Darwin.
func archived(context.Context, store.PreparedEmptyInput, capability.HandoffRules) (map[string]File, error) {
	return nil, handoff.Refused
}
