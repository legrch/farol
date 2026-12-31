package effect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked, and names its task. An error other than
// task.ErrUnknown or capability.ErrHandoffHeld says that this call stored nothing.
func (c *Capability) Create(ctx context.Context, by capability.HandoffParty, creation capability.HandoffCreation) (taskID string, receipt task.Receipt, err error) {
	effect := capability.HandoffEffect{Action: task.Create, OperationID: creation.OperationID, TaskID: c.taskID(creation.OperationID), Message: creation.Message, Selection: task.Selection{ProjectID: creation.ProjectID}}
	over := func(ctx context.Context) (capability.HandoffGrants, error) { return c.over(ctx, creation.ProjectID) }
	receipt, err = c.change(ctx, by, effect, over, func(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
		return c.create(ctx, grant, effect, creation.Revision)
	})
	if err != nil {
		return "", task.Receipt{}, err
	}
	return effect.TaskID, receipt, nil
}

// taskID is derived, so that a repeat in another run names the same task.
func (c *Capability) taskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + c.d.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// create admits a new task in the granted folder at the revision the caller saw.
func (c *Capability) create(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect, revision string) (none capability.HandoffScope, err error) {
	binding := grant.Selection.Binding()
	// The grant is of the project that was asked for, under the ID it was listed by.
	if (publication.Candidate{Binding: binding}).ID() != effect.Selection.ProjectID {
		return none, task.ErrIdentity
	}
	if !grant.Capabilities.Create {
		return none, task.ErrUnsupported
	}
	if err := c.idle(ctx, grant); err != nil {
		return none, err
	}
	// True for this moment only: nothing keeps the folder at the revision.
	if head, err := c.d.Revisions.Head(ctx, binding.Writer); err != nil || head == "" {
		return none, task.ErrUnavailable
	} else if head != revision {
		return none, task.ErrRevision
	}
	admission := task.AdmissionBinding{OwnerID: c.d.Origin.OwnerID, TaskID: effect.TaskID, TaskEpoch: 1}
	for _, minted := range []*string{&admission.SessionID, &admission.ParticipantID, &admission.TurnID} {
		if *minted, err = c.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	effect.Selection = selected(binding)
	return capability.HandoffScope{Grant: grant, Turn: admission.Current()}, nil
}

// over finds the listed project of a create and answers the route to it. It runs
// before the turnstile, in the execution part of the call, so finding a Codex
// never takes the time to settle. Nothing is stored yet.
func (c *Capability) over(ctx context.Context, projectID string) (capability.HandoffGrants, error) {
	execution, cancel := c.d.Budget.Execution(ctx)
	defer cancel()
	listed, err := c.d.Projects.Projects(execution)
	if err != nil {
		return nil, err
	}
	for _, candidate := range listed.Candidates {
		if candidate.ID() == projectID {
			return chosen{c.d.Agents, candidate}, nil
		}
	}
	return nil, task.ErrProjectChanged
}

// chosen is the route of one create: the grant of work on the project that was
// found, made when it is read.
type chosen struct {
	agents  capability.AgentGrants
	project publication.Candidate
}

func (f chosen) Current(ctx context.Context) (*capability.HandoffGrant, error) {
	return f.agents.Execute(ctx, f.project)
}
