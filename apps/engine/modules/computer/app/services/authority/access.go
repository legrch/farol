package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	folderrules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// Guide sends each change through the same admission and journal as Apply.
type Guide struct {
	owner    *Service
	observed func(string)
}

func NewGuide(owner *Service, observed func(string)) Guide { return Guide{owner, observed} }

var _ capability.GuideAuthority = Guide{}

func (g Guide) ApplyGuide(ctx context.Context, step access.Step) capability.GuideOutcome {
	command, ok := g.request(step)
	if !ok {
		return capability.GuideOutcome{Status: "refused", Code: codeInput}
	}
	result, err := g.owner.Apply(ctx, command)
	if err != nil || result == nil {
		return capability.GuideOutcome{Status: "unknown"}
	}
	answer := capability.GuideOutcome{Status: "unknown", Code: result.Code}
	if result.Verified != nil {
		g.report(result.Verified.Drift)
		answer.Binding = result.Verified.Binding
	}
	switch result.Status {
	case Done:
		answer.Status = "done"
		if result.Code != "" && !step.CommitsFull() {
			answer.Status = "failed"
		}
	case Refused:
		answer.Status = "refused"
	}
	return answer
}

// request builds the journal command and settings input from the same fields.
// The guide cannot supply an arbitrary command or a confirmation of a mark.
func (g Guide) request(step access.Step) (ApplyCommand, bool) {
	input := document.New()
	if step.WorkspaceID != "" {
		input = input.With("workspaceId", step.WorkspaceID)
	}
	var command string
	kind := step.Kind
	switch kind {
	case "access":
		command = "computer.update-access"
		input = input.With("access", step.Value)
	case "policy":
		command = "computer.update-file-policy"
		input = input.With("filePolicy", step.Value)
	case "commands":
		command = "computer.update-commands"
		input = input.With("commands", step.Value)
	case "git":
		if step.Value != "true" && step.Value != "false" {
			return ApplyCommand{}, false
		}
		command, kind = "computer.update-git-history", "history"
		input = input.With("approved", step.Value == "true")
	case "verify":
		body := document.New().With("kind", "computer.verify-workspace").With("workspaceId", step.WorkspaceID).With("checkId", step.CheckID)
		return ApplyCommand{Command: string(document.Compact(body)), Verify: &authority.Verification{WorkspaceID: step.WorkspaceID, CheckID: step.CheckID, Generation: step.Generation}}, true
	default:
		return ApplyCommand{}, false
	}
	now := g.owner.deps.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	// The stop journal hashes the original desktop field order.
	body := document.New().With("kind", command)
	for _, key := range input.Keys() {
		body = body.With(key, input.Get(key))
	}
	return ApplyCommand{Command: string(document.Compact(body)),
		Change: &authority.Change{Kind: kind, Now: now, Revision: step.Revision, CommandGeneration: step.CommandGeneration, Generation: step.Generation, Input: document.Compact(input),
			ReduceOnly: kind == "commands" && step.Generation == nil}}, true
}

// A changed device number is diagnostic only. Never log the folder path.
func (g Guide) report(drift folderrules.Drift) {
	if drift == folderrules.Renumbered || drift == folderrules.Different {
		g.observed(`FAROL_WORKSPACE_ROOT_OBSERVED:{"drift":"` + string(drift) + `"}`)
	}
}
