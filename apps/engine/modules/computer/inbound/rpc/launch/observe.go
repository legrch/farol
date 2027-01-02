package launch

import (
	"context"

	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.Empty, *computer.LaunchState]{
	Response: "ComputerLaunchState",
}

// Observe says where the launch stands.
func (s *Server) Observe(ctx context.Context, _ *computer.LaunchObserveRequest) (*computer.LaunchState, error) {
	now, err := s.lifetime.Observe(ctx)
	if err != nil {
		return nil, err
	}
	// A fence that cannot be listed counts as holding a record.
	recorded, err := s.fence.Standing(ctx)
	state := &computer.LaunchState{
		LifecycleId:  now.Revision.Lifetime,
		StopRevision: uint64(now.Revision.Stop),
		Stopping:     now.Stopping,
		Unconfirmed:  now.Unconfirmed,
		Interrupted:  now.Interrupted,
		Fenced:       err != nil || recorded,
	}
	if proof := now.Proof; proof != nil {
		state.Proof = &computer.LaunchProof{
			LifecycleId:         proof.Lifetime,
			StopRevision:        uint64(proof.Stop),
			PreparationRevision: uint64(proof.Preparation),
		}
	}
	return state, nil
}
