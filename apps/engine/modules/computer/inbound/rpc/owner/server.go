// Package owner serves commands on the desktop pipe.
package owner

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ownersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type processes interface {
	ListProcesses(context.Context) (*ownersvc.ListProcessesResult, error)
	StopProcess(context.Context, ownersvc.StopProcessCommand) (*ownersvc.StopProcessResult, error)
}

type Server struct {
	processes processes
}

func New(processes processes) *Server {
	return &Server{processes: processes}
}

func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterOwnerServiceHandler(server, s)
}

func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.owner.list": listing.Read(refusal).Shared(),
		"computer.owner.stop": stopping.Effect(refusal).Beside(),
	})
}

func refusal(err error) (*envelope.Outcome, error) {
	if err == context.Canceled {
		return nil, err
	}
	var failure *domain.ProcessFailure
	if errors.As(err, &failure) && !failure.Unknown {
		return &envelope.Outcome{
			Status: "refused",
			Code:   failure.Code,
		}, nil
	}
	return &envelope.Outcome{
		Status: "unknown",
		Code:   "PROCESS_OUTCOME_UNKNOWN",
	}, nil
}
