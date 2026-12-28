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
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Owner is the owner of the connection as the desktop reaches it.
type Owner interface {
	Start(context.Context, service.StartCommand) (*service.StartResult, error)
	Stop(context.Context, service.StopCommand) (*service.StopResult, error)
	Connect(context.Context, service.ConnectCommand) (*service.ConnectResult, error)
	Watch(context.Context, service.WatchQuery) (*service.WatchResult, error)
	Signal(context.Context, service.SignalCommand) (*service.SignalResult, error)
	Launch(context.Context, service.LaunchCommand) (*service.LaunchResult, error)
	CalledOff(context.Context, service.CalledOffCommand) (*service.CalledOffResult, error)
	Supersede(context.Context, service.SupersedeCommand) (*service.SupersedeResult, error)
	Close(context.Context, service.CloseCommand) (*service.CloseResult, error)
	Commanded(context.Context, service.CommandedCommand) (*service.CommandedResult, error)
}

var _ Owner = (*service.Service)(nil)

// Server holds the one owner of the connection.
type Server struct {
	owner Owner
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
	// handedOff says whether a handed-off task is unfinished: none, some or
	// unknown. An update is told it with its stop, after which no connector
	// hands a task off. A launch may have none.
	handedOff func() string
}

// New returns the server over owner, whose answers carry what state reads.
func New(owner Owner, state func(context.Context) (*computerv1.SettingsState, error), handedOff func() string) *Server {
	return &Server{owner: owner, state: state, handedOff: handedOff}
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
		"computer.connector.start":   starting.Once(claim, codeRepeated, refusal).Beside().Gone(abandon),
		"computer.connector.stop":    stopping.Once(claim, codeRepeated, refusal).Beside(),
		"computer.connector.connect": connecting.Once(claim, codeRepeated, refusal).Beside(),
		"computer.connector.signal":  signalling.Once(claim, codeRepeated, refusal).Beside(),
		"computer.resume.signal":     resuming.Once(claim, codeRepeated, refusal).Beside(),
		"computer.connector.observe": observing.Read(refusal).Beside(),
	})
}

// shown is the document an answer carries. The command is over, so a request that
// ended meanwhile does not take its answer away.
func (s *Server) shown(ctx context.Context) (*computerv1.SettingsState, error) {
	return s.state(context.WithoutCancel(ctx))
}
