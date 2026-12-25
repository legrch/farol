// Package workspace is the typed inbound adapter of the calls on one approved
// workspace. A method decodes its request, asks the module's use case once and
// encodes its answer. What the desktop sees stays decided by the wire schema,
// which checks a body before it is decoded here and an answer after.
package workspace

import (
	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/invocation"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// service holds nothing: what a call may use comes with that call.
type service struct{}

// Register puts the service on server. That publishes no method: boot lists the
// procedures it opens.
func Register(server *connect.Server) {
	computerv1connect.RegisterWorkspaceServiceHandler(server, service{})
}

// OuterName is the name the contract gives method for the desktop, or "" when
// it gives none.
func OuterName(method protoreflect.MethodDescriptor) string { return invocation.Name(method) }
