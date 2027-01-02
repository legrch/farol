package effect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked, and names its task. An error other than
// domain.ErrUnknown or capability.ErrHandoffHeld says that this call stored nothing.
func (c *Capability) Create(ctx context.Context, input capabilityport.CreateParams) (*capabilityport.CreateResult, error) {
	by, creation := input.Party, input.Creation

	effect := capabilityport.HandoffEffect{
		Action:      task.Create,
		OperationID: creation.OperationID,
		TaskID:      c.taskID(creation.OperationID),
		Message:     creation.Message,
		Selection:   task.Selection{ProjectID: creation.ProjectID},
	}
	over := func(ctx context.Context) (capabilityport.HandoffGrants, task.Binding, error) {
		return c.over(ctx, creation.ProjectID)
	}
	receipt, _, err := c.change(ctx, by, effect, over, func(ctx context.Context, client task.Client, grant *capabilityport.HandoffGrant, effect *capabilityport.HandoffEffect) (capabilityport.HandoffScope, error) {
		return c.create(ctx, client, grant, effect, creation.Revision)
	})
	if err != nil {
		return nil, err
	}
	return &capabilityport.CreateResult{
		TaskID:  effect.TaskID,
		Receipt: receipt,
	}, nil
}

// taskID is derived, so that a repeat in another run names the same task.
func (c *Capability) taskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + c.d.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// create admits a new task in the granted folder at the revision the caller saw.
func (c *Capability) create(ctx context.Context, client task.Client, grant *capabilityport.HandoffGrant, effect *capabilityport.HandoffEffect, revision string) (none capabilityport.HandoffScope, err error) {
	binding := grant.Selection.Binding()
	// The grant is of the project that was asked for, under the ID it was listed by.
	if (publication.Candidate{Binding: binding}).ID() != effect.Selection.ProjectID {
		return none, domain.ErrIdentity
	}
	if !grant.Capabilities.Create {
		return none, domain.ErrUnsupported
	}
	if err := c.idle(ctx, client, grant); err != nil {
		return none, err
	}
	// True for this moment only: nothing keeps the folder at the revision.
	if head, err := c.d.Revisions.Head(ctx, binding.Writer); err != nil || head == "" {
		return none, domain.ErrUnavailable
	} else if head != revision {
		return none, domain.ErrRevision
	}
	admission := task.AdmissionBinding{
		Client:    client.Stored(),
		OwnerID:   c.d.Origin.OwnerID,
		TaskID:    effect.TaskID,
		TaskEpoch: 1,
	}
	for _, minted := range []*string{&admission.SessionID, &admission.ParticipantID, &admission.TurnID} {
		if *minted, err = c.d.IDs.New(); err != nil {
			return none, domain.ErrUnavailable
		}
	}
	effect.Selection = selected(binding)
	return capabilityport.HandoffScope{
		Grant: grant,
		Turn:  admission.Current(),
	}, nil
}

// over finds the listed project of a create and answers the route to it. It runs
// before the turnstile, in the execution part of the call, so finding a Codex
// never takes the time to settle. Nothing is stored yet.
func (c *Capability) over(ctx context.Context, projectID string) (capabilityport.HandoffGrants, task.Binding, error) {
	var none task.Binding
	window := c.d.Budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	listed, err := c.d.Projects.Projects(execution)
	if err != nil {
		return nil, none, err
	}
	for _, candidate := range listed.Candidates {
		if candidate.ID() == projectID {
			return c.d.Access.Chosen(candidate), candidate.Binding, nil
		}
	}
	return nil, none, domain.ErrProjectChanged
}
