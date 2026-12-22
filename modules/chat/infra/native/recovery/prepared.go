//go:build !darwin

package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// pending is refused: a prepared recovery is inspected only on Darwin.
func pending(port.PreparedEmptyInput) (File, error) { return File{}, handoff.Refused }

// archived is refused: a prepared recovery is inspected only on Darwin.
func archived(context.Context, port.PreparedEmptyInput, port.HandoffRules) (map[string]File, error) {
	return nil, handoff.Refused
}
