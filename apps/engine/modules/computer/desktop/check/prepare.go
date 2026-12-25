package check

import (
	"context"
	"encoding/json"

	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

type prepareBody struct {
	OperationID        string      `json:"operationId"`
	Mode               domain.Mode `json:"mode"`
	AppName            string      `json:"appName"`
	Model              string      `json:"model"`
	TunnelID           string      `json:"tunnelId"`
	WorkspaceID        string      `json:"workspaceId,omitempty"`
	Challenge          string      `json:"challenge,omitempty"`
	ChallengeDigest    string      `json:"challengeDigest"`
	AttachmentDigest   string      `json:"attachmentDigest,omitempty"`
	ComputerGeneration string      `json:"computerGeneration"`
	DocumentDigest     string      `json:"documentDigest"`
}

type prepareView struct {
	OperationID    string  `json:"operationId"`
	Phase          string  `json:"phase"`
	Mode           string  `json:"mode"`
	CheckID        *string `json:"checkId,omitempty"`
	WorkspaceID    string  `json:"workspaceId,omitempty"`
	Prompt         string  `json:"prompt"`
	PromptDigest   string  `json:"promptDigest"`
	ScopeDigest    string  `json:"scopeDigest"`
	DocumentDigest string  `json:"documentDigest"`
}

// prepare asks the owner for the exact prompt and fresh status nonce of a
// claimed attempt. It arms and dispatches nothing. The body names the claimed
// attempt, which is never this request's own identity.
func (a *Adapter) prepare() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil ||
			wire.Validate("ComputerCheckPrepareRequest", r.Body) != nil {
			return envelope.InvalidRequest()
		}
		var req prepareBody
		if json.Unmarshal(r.Body, &req) != nil || req.OperationID == r.OperationID || req.OperationID == "" {
			return envelope.InvalidRequest()
		}
		if !a.ready() {
			return nil, workspacect.StoreUnavailable()
		}
		e, prompt, err := a.owner.Prepare(ctx, req.OperationID, connectorsvc.ConnectionCheckSelection{
			Mode: req.Mode, AppName: req.AppName, Model: req.Model,
			TunnelID: req.TunnelID, WorkspaceID: req.WorkspaceID,
			Challenge: req.Challenge, ChallengeDigest: req.ChallengeDigest,
			AttachmentDigest:   req.AttachmentDigest,
			ComputerGeneration: req.ComputerGeneration, DocumentDigest: req.DocumentDigest,
		})
		if err != nil {
			return outcome(nil, err)
		}
		return outcome(prepareResult(e, prompt), nil)
	}}
}

func prepareResult(e domain.Entry, prompt string) prepareView {
	var checkID *string
	if e.Scope != nil && e.Scope.CheckID != "" {
		id := e.Scope.CheckID
		checkID = &id
	}
	return prepareView{
		OperationID: e.Request.OperationID, Phase: string(e.Phase),
		Mode: string(e.Scope.Mode), CheckID: checkID, WorkspaceID: e.Scope.WorkspaceID, Prompt: prompt,
		PromptDigest: e.Scope.PromptDigest, ScopeDigest: e.Scope.ScopeDigest, DocumentDigest: e.Scope.DocumentDigest,
	}
}
