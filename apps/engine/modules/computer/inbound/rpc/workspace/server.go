// Package workspace is the typed inbound adapter of the calls on one approved
// workspace. A method decodes its request, asks the module's use case once and
// encodes its answer. What the desktop sees stays decided by the wire schema,
// which checks a body before it is decoded here and an answer after.
package workspace

import (
	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// Server holds nothing: what a call may use comes with that call.
type Server struct{}

// New returns the server.
func New() *Server {
	return &Server{}
}

// Register puts the service on server. That publishes no method: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computer.RegisterWorkspaceServiceHandler(server, s)
}

// OuterName is the name the contract gives method for the desktop, or "" when
// it gives none.
func OuterName(method protoreflect.MethodDescriptor) string {
	return invocation.Name(method)
}
