package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

// TaskPolicy resolves a selection or reads a validated snapshot for a catalogue.
// Read returns nil, nil for a missing policy and domain.ErrUnavailable for a
// missing decoder. Other errors mean the configured policy is invalid.
type TaskPolicy interface {
	Resolve(ctx context.Context, config, selection []byte) (policy.Resolution, error)
	Read(ctx context.Context, config []byte) (*policy.Policy, error)
}
