// Package model translates the path-free Codex rollback.
package model

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type Owner interface {
	Rollback(context.Context, modelsvc.RollbackCommand) (*modelsvc.RollbackResult, error)
}

type Server struct {
	owner Owner
}

func New(owner Owner) *Server {
	return &Server{owner}
}

func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterModelServiceHandler(server, s)
}

func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.model.rollback": rolling.Once(claim, "model_rollback_repeated", unanswered).Beside(),
	})
}

func unanswered(err error) (*envelope.Outcome, error) {
	return nil, err
}
