package workspace

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/netgex/rpc"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
)

var bootstrapping = operation[wire.ComputerBootstrapRequest, *computerv1.BootstrapResponse]{
	name:     "Bootstrap",
	invalid:  "invalid_bootstrap_request",
	departed: "transport",
	envelope: correlated,
	refusal: func(request *wire.ComputerBootstrapRequest, decided *domain.WorkspaceFailure) any {
		return wire.ComputerBootstrapRefusal{
			Request: request,
			Code:    decided.Code,
			Source:  decided.Source,
			Retry:   "never",
		}
	},
	result: bootstrapResult,
}

// Bootstrap is the desktop method of the opened bootstrap.
func Bootstrap(opened map[string]rpc.Method) func(Calls, wire.Context) desktopenvelope.Method {
	return serve(opened, "computer.workspace.bootstrap", bootstrapping)
}

// Bootstrap reads the instructions of one folder, all under the lease of this
// operation. Their text selects no contract and grants nothing.
func (*Server) Bootstrap(ctx context.Context, in *computerv1.BootstrapRequest) (*computerv1.BootstrapResponse, error) {
	call, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := call.service.BootstrapWorkspace(ctx, workspacesvc.BootstrapWorkspaceQuery{
		Expected:          bindingOf(in),
		WorkspaceID:       in.GetWorkspaceId(),
		RelativeDirectory: in.GetRelativeDirectory(),
	})
	if err != nil {
		return nil, call.answer(err, workspace.Disclosed)
	}
	root, err := approvedRoot(out.ApprovedRoot)
	if err != nil || len(out.Instructions) > 33 || !written(out.Root, out.Scope, out.Coverage, out.Consistency, out.Precedence) {
		return nil, errInvalid
	}
	instructions := make([]*computerv1.Instruction, 0, len(out.Instructions))
	for _, entry := range out.Instructions {
		mapped, err := instruction(entry)
		if errors.Is(err, errInvalid) {
			return nil, err
		}
		if err != nil {
			return nil, call.failed(err)
		}
		instructions = append(instructions, mapped)
	}
	return &computerv1.BootstrapResponse{
		OwnerId:           in.GetOwnerId(),
		SessionId:         in.GetSessionId(),
		TaskId:            in.GetTaskId(),
		TaskEpoch:         in.GetTaskEpoch(),
		ParticipantId:     in.GetParticipantId(),
		TurnId:            in.GetTurnId(),
		Generation:        in.GetGeneration(),
		CallId:            in.GetCallId(),
		WorkspaceId:       in.GetWorkspaceId(),
		RelativeDirectory: in.GetRelativeDirectory(),
		Root:              out.Root,
		ApprovedRoot:      root,
		Scope:             out.Scope,
		Complete:          out.Complete,
		Instructions:      instructions,
		Coverage:          out.Coverage,
		Consistency:       out.Consistency,
		Precedence:        out.Precedence,
	}, nil
}

// instruction is entry as its variant in the contract. One the module does not
// publish is an error, never a guess.
func instruction(entry workspacesvc.Instruction) (*computerv1.Instruction, error) {
	switch entry := entry.(type) {
	case workspacesvc.ReadInstruction:
		if written(entry.RelativePath, entry.Text) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_Read{Read: &computerv1.InstructionRead{
				RelativePath: entry.RelativePath,
				Text:         entry.Text,
				Bytes:        entry.Bytes,
			}}}, nil
		}
	case workspacesvc.MissingInstruction:
		if written(entry.RelativePath) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_NotFound{NotFound: &computerv1.InstructionMissing{RelativePath: entry.RelativePath}}}, nil
		}
	case workspacesvc.UnavailableInstruction:
		if written(entry.RelativePath, entry.Code) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_Unavailable{Unavailable: &computerv1.InstructionUnavailable{
				RelativePath: entry.RelativePath,
				Code:         entry.Code,
			}}}, nil
		}
	default:
		return nil, workspace.ContractInvalid()
	}
	return nil, errInvalid
}

func bootstrapResult(out *computerv1.BootstrapResponse) (any, error) {
	entries := make([]any, 0, len(out.GetInstructions()))
	for _, entry := range out.GetInstructions() {
		shown, err := instructionResult(entry)
		if err != nil {
			return nil, err
		}
		entries = append(entries, shown)
	}
	instructions, err := array(entries)
	if err != nil {
		return nil, err
	}
	complete, err := json.Marshal(out.GetComplete())
	if err != nil {
		return nil, err
	}
	return wire.ComputerBootstrapResponse{
		OwnerId:           out.GetOwnerId(),
		SessionId:         out.GetSessionId(),
		TaskId:            out.GetTaskId(),
		TaskEpoch:         desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId:     out.GetParticipantId(),
		TurnId:            out.GetTurnId(),
		Generation:        desktopenvelope.Decimal(out.GetGeneration()),
		CallId:            out.GetCallId(),
		WorkspaceId:       out.GetWorkspaceId(),
		RelativeDirectory: out.GetRelativeDirectory(),
		Root:              out.GetRoot(),
		ApprovedRoot:      rootResult(out.GetApprovedRoot()),
		Scope:             out.GetScope(),
		Complete:          complete,
		Instructions:      instructions,
		Coverage:          out.GetCoverage(),
		Consistency:       out.GetConsistency(),
		Precedence:        out.GetPrecedence(),
	}, nil
}

// instructionResult is one instruction with its status. The schema of the whole
// answer does not look into the list, so each is checked by its own shape.
func instructionResult(entry *computerv1.Instruction) (any, error) {
	var shape string
	var shown any
	switch outcome := entry.GetOutcome().(type) {
	case *computerv1.Instruction_Read:
		shape, shown = "ComputerInstructionRead", wire.ComputerInstructionRead{
			Status:       "read",
			RelativePath: outcome.Read.GetRelativePath(),
			Text:         outcome.Read.GetText(),
			Bytes:        desktopenvelope.Decimal(outcome.Read.GetBytes()),
		}
	case *computerv1.Instruction_NotFound:
		shape, shown = "ComputerInstructionMissing", wire.ComputerInstructionMissing{
			Status:       "not_found",
			RelativePath: outcome.NotFound.GetRelativePath(),
		}
	case *computerv1.Instruction_Unavailable:
		shape, shown = "ComputerInstructionUnavailable", wire.ComputerInstructionUnavailable{
			Status:       "unavailable",
			RelativePath: outcome.Unavailable.GetRelativePath(),
			Code:         outcome.Unavailable.GetCode(),
		}
	default:
		return nil, errInvalid
	}
	if desktopenvelope.ValidateValue(shape, shown) != nil {
		return nil, errInvalid
	}
	return shown, nil
}
