package update

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	owner "github.com/legrch/farol/modules/release/app/services/update"
	"github.com/legrch/farol/transport/desktop"
)

// status is one observation. It grants nothing and runs on the pipe reader.
func (a *Adapter) status() desktop.Method {
	return desktop.Method{Handle: func(_ context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body wire.Empty
		if !desktop.DecodeRead(r, "Empty", &body) {
			return desktop.InvalidRequest()
		}
		service := a.current()
		if service == nil {
			return notOpen()
		}
		return a.state(service)
	}}
}

// state answers open and status.
func (a *Adapter) state(service *owner.Service) (*desktop.Outcome, error) {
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
	return desktop.ShapedResult("ReleaseUpdateState", wire.ReleaseUpdateState{
		Initializing: initializing, View: view(result.View), Quit: quitState(result.Quit),
		HandoffSafe: result.HandoffSafe, Pending: uint32(result.Pending), Lost: result.Lost,
	}, nil)
}
