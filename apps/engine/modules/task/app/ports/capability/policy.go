package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

// TaskPolicy resolves a selection or reads a validated snapshot for a catalogue.
// FindPolicy returns nil, nil for a missing policy and domain.ErrUnavailable for a
// missing decoder. Other errors mean the configured policy is invalid.
type TaskPolicy interface {
	Resolve(context.Context, ResolveParams) (policy.Resolution, error)
	FindPolicy(ctx context.Context, config []byte) (*policy.Policy, error)
}

type ResolveParams struct {
	Config    []byte
	Selection []byte
}
