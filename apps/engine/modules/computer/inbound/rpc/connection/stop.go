package connection

import (
	"context"
	"math"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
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
	by := service.Stopper(in.GetKind())
	if in.GetResume() {
		if by != service.Owner {
			return nil, errRequest
		}
		by = service.Change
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
	result, err := s.owner.Stop(bounded, service.StopCommand{By: by})
	if err != nil {
		return nil, err
	}
	var handedOff *string
	if by == service.Update && s.handedOff != nil {
		handedOff = optional(s.handedOff())
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computerv1.ConnectorStopped{Status: statuses[result.Status], Code: optional(result.Code), State: state,
		Drain: optional(result.Drain), HandedOff: handedOff}, nil
}
