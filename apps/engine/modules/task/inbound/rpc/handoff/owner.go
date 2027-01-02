package handoff

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// Owned are the operations of the owner.
type Owned interface {
	ListHandoffs(context.Context) (*ownersvc.ListHandoffsResult, error)
	ReleaseHandoff(context.Context, ownersvc.ReleaseHandoffCommand) (*ownersvc.ReleaseHandoffResult, error)
	StopHandoff(context.Context, ownersvc.StopHandoffCommand) (*ownersvc.StopHandoffResult, error)
}

// Owner holds the owner's operations.
type Owner struct {
	owned Owned
}

// NewOwner returns the owner's server over owned.
func NewOwner(owned Owned) *Owner {
	return &Owner{owned}
}

// Register puts the owner's methods on server.
func (o *Owner) Register(server *connect.Server) {
	taskv1connect.RegisterOwnerServiceHandler(server, o)
}

// OwnerMethods are for the host pipe and no other: the connector serves a closed
// list of names that has none of them.
func OwnerMethods(opened map[string]rpc.Method) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.owner.list": inventorying.Read(refusal).Shared(),
		// Codex may take its time over an interrupt, and the pipe goes on.
		"task.owner.release": releasing.Effect(refusal).Beside(),
		"task.owner.stop":    stopping.Effect(refusal).Beside(),
	})
}
