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
	return envelope.Method{Handle: func(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.Empty
		if !envelope.DecodeRead(r, "Empty", &body) {
			return envelope.InvalidRequest()
		}
		service := a.current()
		if service == nil {
			return notOpen()
		}
		return a.state(service)
	}}
}

// state answers open and status.
func (a *Adapter) state(service *owner.Service) (*envelope.Outcome, error) {
	// Read before the observation, so a state that says initialize ended also
	// shows what it left.
	initializing := true
	select {
	case <-a.initialized:
		initializing = false
	default:
	}
	result, err := service.Status(context.Background(), owner.StatusQuery{})
	if err != nil {
		return failed(err)
	}
	a.mu.Lock()
	ports := a.ports
	a.mu.Unlock()
	return envelope.ShapedResult("ReleaseUpdateState", wire.ReleaseUpdateState{
		Initializing: initializing, View: view(result.View), Quit: quitState(result.Quit),
		HandoffSafe: result.HandoffSafe, Pending: uint32(result.Pending), Lost: result.Lost,
		HeldAutomaticUpdatePreference: held(ports.WriteAutomatic, result.Automatic),
		HeldInstallOnQuitPreference:   held(ports.WriteOnQuit, result.OnQuit),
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
