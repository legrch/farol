package workspace

import (
	"context"
	"encoding/json"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

var bootstrapping = operation[wire.ComputerBootstrapRequest, *computerv1.BootstrapResponse]{
	name: "Bootstrap", invalid: "invalid_bootstrap_request", departed: "transport", staying: true, envelope: correlated,
	refusal: func(request *wire.ComputerBootstrapRequest, decided *workspacedomain.Failure) any {
		return wire.ComputerBootstrapRefusal{Request: request, Code: decided.Code, Source: decided.Source, Retry: "never"}
	},
	result: bootstrapResult,
}

// Bootstrap is the desktop method of the opened bootstrap.
func Bootstrap(opened map[string]rpc.Method) func(workspacect.Factory[workspacect.BootstrapRequest], wire.Context) desktopenvelope.Method {
	return serve[workspacect.BootstrapRequest](opened, "computer.workspace.bootstrap", bootstrapping)
}

// Bootstrap reads the instructions of one folder, all under the lease of this
// operation. Their text selects no contract and grants nothing.
func (*Server) Bootstrap(ctx context.Context, in *computerv1.BootstrapRequest) (*computerv1.BootstrapResponse, error) {
	request := bootstrapRequest(in)
	contract, call, err := lease(ctx, request)
	if err != nil {
		return nil, err
	}
	out, err := contract.Bootstrap(ctx, request)
	if err != nil {
		return nil, call.failed(err)
	}
	if out == nil {
		return nil, errMissing
	}
	// A mismatched owner result is unknown, never disclosed as success.
	if request != (workspacect.BootstrapRequest{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID,
		TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID, RelativeDirectory: out.RelativeDirectory}) {
		return nil, errCrossed
	}
	root, err := approvedRoot(out.ApprovedRoot)
	if err != nil || len(out.Instructions) > 33 || !written(out.Root, out.Scope, out.Coverage, out.Consistency, out.Precedence) {
		return nil, errInvalid
	}
	instructions := make([]*computerv1.Instruction, 0, len(out.Instructions))
	for _, entry := range out.Instructions {
		mapped, err := instruction(entry)
		if err != nil {
			return nil, err
		}
		instructions = append(instructions, mapped)
	}
	return &computerv1.BootstrapResponse{OwnerId: out.OwnerID, SessionId: out.SessionID, TaskId: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantId: out.ParticipantID, TurnId: out.TurnID, Generation: out.Generation, CallId: out.CallID, WorkspaceId: out.WorkspaceID, RelativeDirectory: out.RelativeDirectory,
		Root: out.Root, ApprovedRoot: root, Scope: out.Scope, Complete: out.Complete, Instructions: instructions,
		Coverage: out.Coverage, Consistency: out.Consistency, Precedence: out.Precedence}, nil
}

func bootstrapRequest(in *computerv1.BootstrapRequest) workspacect.BootstrapRequest {
	return workspacect.BootstrapRequest{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration(), CallID: in.GetCallId(), WorkspaceID: in.GetWorkspaceId(), RelativeDirectory: in.GetRelativeDirectory()}
}

// instruction is entry as its variant in the contract. One the module does not
// publish is an error, never a guess.
func instruction(entry workspacect.Instruction) (*computerv1.Instruction, error) {
	switch entry := entry.(type) {
	case workspacect.ReadInstruction:
		if written(entry.RelativePath, entry.Text) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_Read{Read: &computerv1.InstructionRead{RelativePath: entry.RelativePath, Text: entry.Text, Bytes: entry.Bytes}}}, nil
		}
	case workspacect.MissingInstruction:
		if written(entry.RelativePath) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_NotFound{NotFound: &computerv1.InstructionMissing{RelativePath: entry.RelativePath}}}, nil
		}
	case workspacect.UnavailableInstruction:
		if written(entry.RelativePath, entry.Code) {
			return &computerv1.Instruction{Outcome: &computerv1.Instruction_Unavailable{Unavailable: &computerv1.InstructionUnavailable{RelativePath: entry.RelativePath, Code: entry.Code}}}, nil
		}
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
	return wire.ComputerBootstrapResponse{OwnerId: out.GetOwnerId(), SessionId: out.GetSessionId(), TaskId: out.GetTaskId(), TaskEpoch: desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(), TurnId: out.GetTurnId(), Generation: desktopenvelope.Decimal(out.GetGeneration()), CallId: out.GetCallId(), WorkspaceId: out.GetWorkspaceId(), RelativeDirectory: out.GetRelativeDirectory(),
		Root: out.GetRoot(), ApprovedRoot: rootResult(out.GetApprovedRoot()), Scope: out.GetScope(), Complete: complete, Instructions: instructions,
		Coverage: out.GetCoverage(), Consistency: out.GetConsistency(), Precedence: out.GetPrecedence()}, nil
}

// instructionResult is one instruction with its status. The schema of the whole
// answer does not look into the list, so each is checked by its own shape.
func instructionResult(entry *computerv1.Instruction) (any, error) {
	var shape string
	var shown any
	switch outcome := entry.GetOutcome().(type) {
	case *computerv1.Instruction_Read:
		shape, shown = "ComputerInstructionRead", wire.ComputerInstructionRead{Status: "read", RelativePath: outcome.Read.GetRelativePath(), Text: outcome.Read.GetText(), Bytes: desktopenvelope.Decimal(outcome.Read.GetBytes())}
	case *computerv1.Instruction_NotFound:
		shape, shown = "ComputerInstructionMissing", wire.ComputerInstructionMissing{Status: "not_found", RelativePath: outcome.NotFound.GetRelativePath()}
	case *computerv1.Instruction_Unavailable:
		shape, shown = "ComputerInstructionUnavailable", wire.ComputerInstructionUnavailable{Status: "unavailable", RelativePath: outcome.Unavailable.GetRelativePath(), Code: outcome.Unavailable.GetCode()}
	default:
		return nil, errInvalid
	}
	if desktopenvelope.ValidateValue(shape, shown) != nil {
		return nil, errInvalid
	}
	return shown, nil
}
