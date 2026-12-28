package check

import (
	"context"

	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.ComputerCheckPrepareRequest, *computerv1.CheckPrepareResponse]{
	Request: "ComputerCheckPrepareRequest", Response: "ComputerCheckPrepareResponse", Ended: ended[wire.ComputerCheckPrepareRequest],
	Result: func(out *computerv1.CheckPrepareResponse) (any, error) {
		return wire.ComputerCheckPrepareResponse{OperationId: out.GetOperationId(), Phase: out.GetPhase(), Mode: out.GetMode(),
			CheckId: out.CheckId, WorkspaceId: out.WorkspaceId, Prompt: out.GetPrompt(), PromptDigest: out.GetPromptDigest(),
			ScopeDigest: out.GetScopeDigest(), DocumentDigest: out.GetDocumentDigest()}, nil
	},
}

// Prepare asks the owner for the exact prompt and fresh status nonce of a
// claimed attempt. It arms and dispatches nothing. The body names the claimed
// attempt, which is never this call's own identity.
func (s *Server) Prepare(ctx context.Context, in *computerv1.CheckPrepareRequest) (*computerv1.CheckPrepareResponse, error) {
	if in.GetOperationId() == "" || in.GetOperationId() == invocation.Operation(ctx) {
		return nil, errRequest
	}
	if !s.ready() {
		return nil, workspacect.StoreUnavailable()
	}
	entry, prompt, err := s.owner.Prepare(ctx, in.GetOperationId(), connectorsvc.ConnectionCheckSelection{
		Mode: domain.Mode(in.GetMode()), AppName: in.GetAppName(), Model: in.GetModel(),
		TunnelID: in.GetTunnelId(), WorkspaceID: in.GetWorkspaceId(),
		Challenge: in.GetChallenge(), ChallengeDigest: in.GetChallengeDigest(),
		AttachmentDigest:   in.GetAttachmentDigest(),
		ComputerGeneration: in.GetComputerGeneration(), DocumentDigest: in.GetDocumentDigest(),
	})
	if err != nil {
		return nil, err
	}
	scope := entry.Scope
	return &computerv1.CheckPrepareResponse{
		OperationId: entry.Request.OperationID, Phase: string(entry.Phase), Mode: string(scope.Mode),
		CheckId: optional(scope.CheckID), WorkspaceId: optional(scope.WorkspaceID), Prompt: prompt,
		PromptDigest: scope.PromptDigest, ScopeDigest: scope.ScopeDigest, DocumentDigest: scope.DocumentDigest,
	}, nil
}
