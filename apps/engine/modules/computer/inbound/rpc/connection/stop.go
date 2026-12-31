package connection

import (
	"context"
	"math"
	"time"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var stopping = invocation.Call[wire.ComputerConnectorStop, *computerv1.ConnectorStopped]{
	Request: "ComputerConnectorStop", Response: "ComputerConnectorStopped", Ended: ended[wire.ComputerConnectorStop],
}

// Stop stops the connector. An owner's Stop of the folder flow stops it as a
// change.
func (s *Server) Stop(ctx context.Context, in *computerv1.ConnectorStop) (*computerv1.ConnectorStopped, error) {
	by := connectiondomain.Stopper(in.GetKind())
	if by != connectiondomain.Owner && by != connectiondomain.Quit && by != "renewed" {
		return nil, invocation.ErrRequest
	}
	if in.GetResume() {
		if by != connectiondomain.Owner {
			return nil, invocation.ErrRequest
		}
		by = connectiondomain.Change
	}
	bounded := ctx
	if in.DeadlineMillis != nil {
		// A deadline that is over bounds the waiting to nothing; the halt runs all
		// the same.
		until := time.UnixMilli(int64(min(*in.DeadlineMillis, math.MaxInt64)))
		own, done := context.WithDeadline(ctx, until)
		defer done()
		bounded = own
	}
	result := s.owner.Stop(bounded, connectioncap.StopCommand{By: by})
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorStopped{Status: statuses[result.Status], Code: optional(result.Code), State: state}, nil
}
