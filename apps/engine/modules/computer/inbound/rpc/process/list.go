package process

import (
	"context"
	"strconv"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.ComputerConnectorProcessList, *computerv1.ConnectorProcessJobs]{
	Response: "ComputerConnectorProcessJobs",
	Ended:    ended[wire.ComputerConnectorProcessList],
}

func (s *Server) List(ctx context.Context, in *computerv1.ConnectorProcessList) (*computerv1.ConnectorProcessJobs, error) {
	if err := s.check(ctx, execution(in.GetExecution())); err != nil {
		return nil, err
	}
	out, err := s.commands().List(ctx, processsvc.ListQuery{})
	if err != nil {
		return nil, err
	}
	result := &computerv1.ConnectorProcessJobs{
		Execution: executionMessage(s.slot.Execution()),
		CallId:    in.GetCallId(),
		More:      out.More,
	}
	for _, job := range out.Jobs {
		result.Jobs = append(result.Jobs, &computerv1.ConnectorProcessJob{
			OperationId: job.OperationID,
			Handle:      job.Handle,
			State:       string(job.State),
			StartedAt:   strconv.FormatInt(job.StartedAt, 10),
		})
	}
	return result, nil
}
