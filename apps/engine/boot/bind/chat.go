// Package bind lists the typed calls that are opened for the desktop, in one file
// for each module. A procedure that is registered and not listed here is served
// nowhere.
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

// Chat opens the calls of the chat services that this launch has.
func Chat(archive *archiveapp.Service, operations *operationapp.Service) (map[string]envelope.Method, error) {
	server := connect.NewServer()
	archiverpc.Register(server, archive)
	operationrpc.Register(server, operations)
	opened, err := rpc.Bind(server, invocation.Name,
		chatv1connect.ArchiveServiceListProcedure,
		chatv1connect.ArchiveServiceReadProcedure,
		chatv1connect.OperationServiceReadProcedure,
		chatv1connect.OperationServiceAcknowledgeProcedure,
		chatv1connect.OperationServiceRecoverProcedure,
	)
	if err != nil {
		return nil, err
	}
	return envelope.Merge(
		envelope.When(archive != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) }),
		envelope.When(operations != nil, func() map[string]envelope.Method { return operationrpc.Methods(opened) }),
	)
}
