package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// status is one observation. It grants nothing and runs on the pipe reader.
func (a *Adapter) status() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.Empty
		if !envelope.DecodeRead(r, "Empty", &body) {
			return envelope.InvalidRequest()
		}
		return state(a.lifetime.Status(ctx, owner.StatusQuery{}))
	}}
}

// state answers open and status.
func state(at *owner.Standing, err error) (*envelope.Outcome, error) {
	if err != nil {
		return failed(err)
	}
	return envelope.ShapedResult("ReleaseUpdateState", wire.ReleaseUpdateState{
		Initializing: at.Initializing, View: view(at.View), Quit: quitState(at.Quit),
		HandoffSafe: at.HandoffSafe, Pending: uint32(at.Pending), Lost: at.Lost,
		HeldAutomaticUpdatePreference: held(at.Ports.WriteAutomatic, at.Automatic),
		HeldInstallOnQuitPreference:   held(at.Ports.WriteOnQuit, at.OnQuit),
	}, nil)
}

// held is the choice of a lifetime that can write it, nil otherwise. It is how a
// write that ended late is seen when no port reads the choice: the view leaves
// it out then.
func held(writable bool, choice rules.Preference) *wire.ReleaseUpdatePreference {
	if !writable || choice.Status == "" {
		return nil
	}
	out := preference(choice)
	return &out
}
