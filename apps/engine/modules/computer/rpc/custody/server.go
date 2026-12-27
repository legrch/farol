// Package custody is the typed inbound adapter of the connector key and the app
// verification: the computer.custody.* methods over their one owner, one for
// each of its commands. Every answer carries the settings as they then stand,
// and none carries the key or names its file.
//
// The key crosses the private pipe once, in the body of configure. It is held as
// a connector.Secret from there on, and no other place keeps it.
package custody

import (
	"context"

	"connectrpc.com/connect/v2"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Mapping is how the adapter of the settings state spells it. Composition
// supplies it.
type Mapping struct {
	State func(*computerv1.SettingsState) wire.SettingsDocumentState
}

// Server holds the one owner of the key.
type Server struct {
	custody *service.Service
	// state is the settings document as its owner now shows it.
	state func(context.Context) (*computerv1.SettingsState, error)
}

// New returns the server over custody, whose answers carry what state reads.
func New(custody *service.Service, state func(context.Context) (*computerv1.SettingsState, error)) *Server {
	return &Server{custody, state}
}

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	computerv1connect.RegisterCustodyServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends an effect's
// operation ID before the effect. Each may wait for the key owner's turn or the
// settings writer's, so all run beside the other calls.
func Methods(opened map[string]rpc.Method, claim func(string) error, mapping Mapping) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"computer.custody.configure": call[wire.ComputerCustodyConfigure]("ComputerCustodyConfigure", mapping).Once(claim, codeRepeated, refusal).Beside(),
		"computer.custody.begin":     call[wire.ComputerCustodyBegin]("ComputerCustodyBegin", mapping).Read(refusal).Beside(),
		"computer.custody.claim":     call[wire.ComputerCustodyClaim]("ComputerCustodyClaim", mapping).Once(claim, codeRepeated, refusal).Beside(),
		"computer.custody.clear":     call[wire.ComputerCustodyClear]("ComputerCustodyClear", mapping).Once(claim, codeRepeated, refusal).Beside(),
		"computer.custody.attach":    call[wire.ComputerCustodyAttach]("ComputerCustodyAttach", mapping).Once(claim, codeRepeated, refusal).Beside(),
		"computer.custody.settle":    call[wire.Empty]("Empty", mapping).Once(claim, codeRepeated, refusal).Beside(),
	})
}

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// answered is one outcome with the settings; a method adds what only it answers.
func (s *Server) answered(ctx context.Context, outcome service.Outcome) (*computerv1.CustodyAnswer, error) {
	state, err := s.state(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.CustodyAnswer{Status: statuses[outcome.Status], State: state}
	if outcome.Code != "" {
		out.Code = &outcome.Code
	}
	return out, nil
}
