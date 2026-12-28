// Package browser is the typed inbound adapter of the page that the desktop drives:
// the chat.browser.* methods over the commands that wait for it, and the JSON of
// those commands and their replies.
package browser

import (
	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Server holds the commands to the page.
type Server struct{ page client.Mailbox }

// New returns the server over page.
func New(page client.Mailbox) *Server { return &Server{page} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	chatv1connect.RegisterBrowserServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. The poll waits beside the
// other calls and is numbered on its own; when the peer that sends it has gone, no
// command can be answered any more. A reply is taken in its order.
func Methods(opened map[string]rpc.Method, page client.Mailbox) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"chat.browser.next":  polling.Read(refusal).Beside().Gone(page.Disconnect).Lane("browser"),
		"chat.browser.reply": spending(replying.Effect(refusal), page.Discard),
	})
}
