package launch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.Empty, *computerv1.LaunchState]{
	Request: "Empty", Response: "ComputerLaunchState", Ended: ended[wire.Empty],
}

// Observe says where the launch stands.
func (s *Server) Observe(ctx context.Context, _ *computerv1.LaunchObserveRequest) (*computerv1.LaunchState, error) {
	now, err := s.lifetime.Observe(ctx, app.ObserveQuery{})
	if err != nil {
		return nil, err
	}
	proven, err := s.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		return nil, err
	}
	// A fence that cannot be listed counts as holding a record.
	standing, err := s.fence.Standing(ctx, fence.StandingQuery{})
	state := &computerv1.LaunchState{LifecycleId: proven.Revision.Lifetime, StopRevision: uint64(proven.Revision.Stop),
		Stopping: now.Stopping, Unconfirmed: now.Unconfirmed, Interrupted: now.Interrupted,
		Fenced: err != nil || standing.Recorded}
	if proof := proven.Proof; proof != nil {
		state.Proof = &computerv1.LaunchProof{LifecycleId: proof.Lifetime,
			StopRevision: uint64(proof.Stop), PreparationRevision: uint64(proof.Preparation)}
	}
	return state, nil
}
