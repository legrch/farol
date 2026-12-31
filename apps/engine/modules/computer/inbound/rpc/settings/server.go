// Package settings is the typed inbound adapter of the settings document: the
// computer.settings.document.* methods over its one writer, one for a change, for
// the publication and for the states the owner shows. Every answer carries the
// document as it then stands. The stopped document of an original stop is written in
// this process alone.
package settings

import (
	"context"

	"connectrpc.com/connect/v2"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the one writer of the settings document as the desktop reaches it.
type Owner interface {
	Ask(context.Context, request.Asked) settingscap.Outcome
	Publish(context.Context, settingscap.Left) *settingscap.Published
	Next(ctx context.Context, after uint64, settled bool) *settingscap.Awaited
	Snapshot(context.Context) *settingscap.Shown
}

// Server holds the one owner of the document.
type Server struct{ owner Owner }

// New returns the server over owner.
func New(owner Owner) *Server {
	return &Server{owner}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterSettingsServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends an effect's
// operation ID before the effect; see Claims. A change waits for the owner's turn
// and the next state for a change, so all run beside the other calls, and the wait
// for the next state is numbered on its own.
func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.settings.document.change":  once(claim, answering[wire.SettingsDocumentChange]("SettingsDocumentChange").Effect(refusal)).Beside(),
		"computer.settings.document.publish": once(claim, answering[wire.SettingsDocumentPublish]("SettingsDocumentPublish").Effect(refusal)).Beside(),
		"computer.settings.document.next":    observing.Read(refusal).Beside().Lane("settings"),
	})
}
