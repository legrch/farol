// Package connection is the typed inbound adapter of the connector's life: the
// computer.connector.* commands and the observation, and computer.resume.signal,
// over their one owner. Every command spends its operation ID before it runs.
//
// The key crosses the private pipe once, in the body of connect. The owner gets
// it as a connector.Secret. The body of the call holds it until the call
// returns; nothing keeps it longer.
package connection

import (
	"context"

	"connectrpc.com/connect/v2"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the owner of the connection as the desktop reaches it.
type Owner interface {
	Start(context.Context, connectioncap.StartCommand) connectiondomain.Outcome
	Stop(context.Context, connectioncap.StopCommand) *connectioncap.StopResult
	Connect(context.Context, connectioncap.ConnectCommand) connectiondomain.Connected
	Watch(context.Context, uint64) *connectioncap.WatchResult
	Signal(context.Context, connectioncap.Event)
	Launch(context.Context, connectioncap.LaunchCommand) (*connectioncap.LaunchResult, error)
	Supersede()
	Close(context.Context) error
	Commanded(context.Context, bool)
}

var _ Owner = (*connectioncap.Capability)(nil)

// Server holds the one owner of the connection.
type Server struct {
	owner Owner
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
}

// New returns the server over owner, whose answers carry what state reads.
func New(owner Owner, state func(context.Context) (*computerv1.SettingsState, error)) *Server {
	return &Server{owner: owner, state: state}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterConnectionServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends a command's
// operation ID before the command, and a repeated one runs nothing. abandon
// tells the owner that the desktop is gone; the start carries it, for every
// start of this process: a connect's and the launch's own resume too.
//
// A start and a Stop last as long as what they wait for, and an observation
// waits for news, so all run beside the other calls: whoever needs an order
// between two of them waits for the first answer.
func Methods(opened map[string]rpc.Method, claim func(string) error, abandon func()) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.connector.start":   starting.Once(claim, codeRepeated, invocation.Refused).Beside().Gone(abandon),
		"computer.connector.stop":    stopping.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.connector.connect": connecting.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.connector.signal":  signalling.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.resume.signal":     resuming.Once(claim, codeRepeated, invocation.Refused).Beside(),
		"computer.connector.observe": observing.Read(invocation.Refused).Beside(),
	})
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (s *Server) shown(ctx context.Context) (*computerv1.SettingsState, error) {
	return s.state(context.WithoutCancel(ctx))
}
