// Package bind lists the typed calls that are opened for the desktop, in one file
// for each module.
package bind

import (
	"connectrpc.com/connect/v2"
	archiveapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	operationapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	archiverpc "github.com/legrch/farol/apps/engine/modules/chat/rpc/archive"
	operationrpc "github.com/legrch/farol/apps/engine/modules/chat/rpc/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Chat is the calls of the chat services that this launch has.
func Chat(archive *archiveapp.Service, operations *operationapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) {
			archiverpc.New(archive).Register(server)
			operationrpc.New(operations).Register(server)
		},
		Procedures: []string{
			chatv1connect.ArchiveServiceListProcedure,
			chatv1connect.ArchiveServiceReadProcedure,
			chatv1connect.OperationServiceReadProcedure,
			chatv1connect.OperationServiceAcknowledgeProcedure,
			chatv1connect.OperationServiceRecoverProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(archive != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) }),
				envelope.When(operations != nil, func() map[string]envelope.Method { return operationrpc.Methods(opened) }),
			}
		},
	}
}
