package bind

import (
	"connectrpc.com/connect/v2"
	archiveapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	operationapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	archiverpc "github.com/legrch/farol/apps/engine/modules/chat/rpc/archive"
	operationrpc "github.com/legrch/farol/apps/engine/modules/chat/rpc/operation"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

// Chat is the calls of the chat services that this launch has.
func Chat(archive *archiveapp.Service, operations *operationapp.Service) Module {
	return Module{
		register: func(server *connect.Server) {
			archiverpc.Register(server, archive)
			operationrpc.Register(server, operations)
		},
		procedures: []string{
			chatv1connect.ArchiveServiceListProcedure,
			chatv1connect.ArchiveServiceReadProcedure,
			chatv1connect.OperationServiceReadProcedure,
			chatv1connect.OperationServiceAcknowledgeProcedure,
			chatv1connect.OperationServiceRecoverProcedure,
		},
		methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(archive != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) }),
				envelope.When(operations != nil, func() map[string]envelope.Method { return operationrpc.Methods(opened) }),
			}
		},
	}
}
