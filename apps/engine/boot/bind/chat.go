// Package bind lists the typed calls that are opened for the desktop, in one file
// for each module. A procedure that is registered and not listed here is served
// nowhere.
package bind

import (
	"connectrpc.com/connect/v2"
	archiveapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	archiverpc "github.com/legrch/farol/apps/engine/modules/chat/rpc/archive"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Chat opens the calls of the chat services that this launch has.
func Chat(archive *archiveapp.Service) (map[string]envelope.Method, error) {
	server := connect.NewServer()
	archiverpc.Register(server, archive)
	opened, err := rpc.Bind(server, invocation.Name,
		chatv1connect.ArchiveServiceListProcedure,
		chatv1connect.ArchiveServiceReadProcedure,
	)
	if err != nil {
		return nil, err
	}
	return envelope.Merge(
		envelope.When(archive != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) }),
	)
}
