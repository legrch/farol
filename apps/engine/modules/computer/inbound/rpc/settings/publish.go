package settings

import (
	"context"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Publish serves the approval anew.
func (s *Server) Publish(ctx context.Context, in *computerv1.SettingsDocumentPublish) (*computerv1.SettingsAnswer, error) {
	left := settingscap.Left{Withheld: in.GetWithheld()}
	if b := in.GetBarrier(); b != nil {
		left.Barrier = &request.Barrier{
			Engine: b.GetEngine(),
			Order:  b.GetOrder(),
		}
	}
	for _, open := range in.GetUnanswered() {
		left.Unanswered = append(left.Unanswered, asked(open))
	}
	for _, item := range in.GetOperations() {
		left.Operations = append(left.Operations, observed(item))
	}
	result := s.owner.Publish(ctx, left)
	out := answered(result.Outcome)
	if len(result.Settled) > 0 || result.Overflow {
		out.Settled = &computerv1.SettingsSettlement{
			Ids:      result.Settled,
			Overflow: result.Overflow,
		}
	}
	return out, nil
}

func observed(item *computerv1.SettingsOperation) request.Operation {
	op := request.Operation{
		ID:     item.GetOperationId(),
		Engine: item.GetEngine(),
		Sent:   item.GetSent(),
	}
	if c := item.GetChange(); c != nil {
		if item.Guide != nil || c.GetCommand() == "" {
			return op
		}
		op.Effect = effect(c)
	}
	if g := item.GetGuide(); g != nil {
		if g.Access != nil && g.GetAccess() == "" || g.Commands != nil && g.GetCommands() == "" || g.FilePolicy != nil && g.GetFilePolicy() == "" {
			return op
		}
		op.Guide = &access.Request{
			OperationID:        g.GetOperationId(),
			WorkspaceID:        g.GetWorkspaceId(),
			Access:             g.GetAccess(),
			Commands:           g.GetCommands(),
			PreviousCommands:   g.GetPreviousCommands(),
			CommandGeneration:  g.CommandGeneration,
			GitHistoryApproved: g.GitHistoryApproved,
			FilePolicy:         g.GetFilePolicy(),
			Continues:          g.GetContinues(),
			PreviousRuntime:    g.GetPreviousRuntime(),
		}
	}
	if r := item.GetReceipt(); r != nil {
		op.Receipt = &request.Receipt{
			Answered:   r.GetAnswered(),
			Status:     r.GetStatus(),
			Code:       r.GetCode(),
			Unrun:      r.GetUnrun(),
			Withheld:   r.Withheld,
			CodexError: r.GetCodexError(),
		}
		if g := r.GetGuide(); g != nil {
			if g.GetStatus() != op.Receipt.Status {
				return request.Operation{}
			}
			op.Receipt.Guide = &access.Answer{
				OperationID: g.GetOperationId(),
				WorkspaceID: g.GetWorkspaceId(),
				State:       g.GetState(),
				Step:        g.GetStep(),
				Code:        g.GetCode(),
			}
		}
	}
	return op
}

// effect preserves the fields the owner used to admit the original command.
func effect(in *computerv1.AuthorityChange) request.Effect {
	out := request.Effect{Command: in.GetCommand()}
	if c := in.GetChange(); c != nil {
		out.Change = &authority.Change{
			Kind:              c.GetKind(),
			Now:               c.GetNow(),
			Revision:          c.Revision,
			CommandGeneration: c.CommandGeneration,
			Input:             []byte(c.GetInput()),
		}
	}
	if add := in.GetAdd(); add != nil {
		out.Add = &authority.Addition{
			SelectionID: add.GetSelectionId(),
			Access:      authority.Access(add.GetAccess()),
		}
		if picked := add.GetPicked(); picked != nil {
			out.Add.Picked = &authority.Picked{
				Answer: picked.GetAnswer(),
				Root:   picked.GetRoot(),
				Label:  picked.GetLabel(),
				Identity: authority.RootIdentity{
					Device: picked.GetIdentity().GetDevice(),
					Inode:  picked.GetIdentity().GetInode(),
				},
			}
		}
	}
	if verify := in.GetVerify(); verify != nil {
		out.Verify = &authority.Verification{
			WorkspaceID: verify.GetWorkspaceId(),
			CheckID:     verify.GetCheckId(),
			Runtime:     verify.GetRuntime(),
			Revision:    verify.ExpectedRevision,
		}
	}
	if codex := in.GetCodex(); codex != nil {
		out.Codex = &settings.CodexChoice{Path: codex.GetPath()}
		if expected := codex.GetExpected(); expected != nil {
			out.Codex.Expected = &settings.Codex{
				ExecutablePath:   expected.GetCanonicalPath(),
				ExecutableSHA256: expected.GetSha256(),
			}
		}
	}
	return out
}
