package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var observing = shaped[wire.Empty, *releasev1.UpdateState]("Empty", "ReleaseUpdateState")

// Status is one observation. It grants nothing and runs on the pipe reader.
func (s *Server) Status(ctx context.Context, _ *releasev1.UpdateStatus) (*releasev1.UpdateState, error) {
	return state(s.updater.Status(ctx, owner.StatusQuery{}))
}

// state answers open and status.
func state(at *owner.Standing, err error) (*releasev1.UpdateState, error) {
	if err != nil {
		return nil, err
	}
	return &releasev1.UpdateState{
		Initializing: at.Initializing, View: view(at.View), Quit: quitState(at.Quit),
		HandoffSafe: at.HandoffSafe, Pending: uint32(at.Pending), Lost: at.Lost,
		HeldAutomaticUpdatePreference: held(at.Ports.WriteAutomatic, at.Automatic),
		HeldInstallOnQuitPreference:   held(at.Ports.WriteOnQuit, at.OnQuit),
	}, nil
}

// held is the choice of a lifetime that can write it, nil otherwise. It is how a
// write that ended late is seen when no port reads the choice: the view leaves
// it out then.
func held(writable bool, choice rules.Preference) *releasev1.UpdatePreference {
	if !writable || choice.Status == "" {
		return nil
	}
	return preference(choice)
}
