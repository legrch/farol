// Package policy is the typed inbound adapter of Task's two reads of its model
// policy: the resolution of one selection and the description of a runtime
// catalogue against the configured models. Both accept observations, not account
// or execution authority, need no native runtime and activate no Task lifecycle.
package policy

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Owner is the model policy of Task, joined to the decoder of runtime catalogues.
type Owner interface {
	ResolvePolicy(context.Context, policysvc.ResolvePolicyQuery) (*policysvc.ResolvePolicyResult, error)
	DescribePolicy(context.Context, policysvc.DescribePolicyQuery) (*policysvc.DescribePolicyResult, error)
}

// Server holds the one owner of the policy.
type Server struct {
	owner Owner
}

// New returns the server over owner.
func New(owner Owner) *Server {
	return &Server{owner}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterPolicyServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. Both are pure, so they run
// beside the other calls.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.model.resolve":   resolving.Read(unresolved).Beside(),
		"task.models.describe": describing.Read(undescribed).Beside(),
	})
}
