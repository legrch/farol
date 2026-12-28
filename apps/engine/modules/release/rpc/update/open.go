package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var opening = shaped[wire.ReleaseUpdateOpen, *releasev1.UpdateState]("ReleaseUpdateOpen", "ReleaseUpdateState")

// Open opens the one updater over the ports the desktop has. The open that built it
// answers once initialize ended, or pending at its deadline.
func (s *Server) Open(ctx context.Context, in *releasev1.UpdateOpen) (*releasev1.UpdateState, error) {
	bounded, cancel, err := bound(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	return state(s.updater.Open(bounded, owner.OpenCommand{Ports: ports(in.GetPorts())}))
}
