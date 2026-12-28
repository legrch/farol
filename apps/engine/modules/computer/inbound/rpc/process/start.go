package process

import (
	"context"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ComputerConnectorProcessStart, *computerv1.ConnectorProcessStarted]{
	Request: "ComputerConnectorProcessStart", Response: "ComputerConnectorProcessStarted", Ended: ended[wire.ComputerConnectorProcessStart],
}

// Start starts one command. The owner asks the check of the slot itself, before
// the dispatch.
func (s *Server) Start(ctx context.Context, in *computerv1.ConnectorProcessStart) (*computerv1.ConnectorProcessStarted, error) {
	if !authority.RelativeCwd(in.GetRelativeCwd()) || strings.ContainsRune(in.GetCommand(), 0) {
		return nil, errRequest
	}
	request := client.ShellInput{WorkspaceID: in.GetWorkspaceId(), RelativeCwd: in.GetRelativeCwd(), Command: in.GetCommand(), Stdin: in.GetStdin(), Write: in.GetWrite()}
	current := execution(in.GetExecution())
	operation := invocation.Operation(ctx)
	out, err := processct.ConnectorShell(s.connector().Shell(ctx, service.ShellCommand{Slot: s.slot, OperationID: operation, CallID: in.GetCallId(), Input: request, Select: s.selected,
		Confirm: func(ctx context.Context) error { return s.check(ctx, current) }}))
	if err != nil {
		return nil, err
	}
	if out == nil || out.OperationID != operation || !envelope.ValidID(out.Handle) {
		return nil, unknown()
	}
	return &computerv1.ConnectorProcessStarted{Execution: executionMessage(s.slot.Execution()), CallId: in.GetCallId(), OperationId: operation, Handle: out.Handle}, nil
}
