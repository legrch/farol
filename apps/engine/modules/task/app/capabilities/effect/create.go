package effect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked, and names its task. An error other than
// task.ErrUnknown or capability.ErrHandoffHeld says that this call stored nothing.
func (c *Capability) Create(ctx context.Context, by capability.HandoffParty, creation capability.HandoffCreation) (taskID string, receipt task.Receipt, err error) {
	effect := capability.HandoffEffect{Action: task.Create, OperationID: creation.OperationID, TaskID: c.taskID(creation.OperationID), Message: creation.Message, Selection: task.Selection{ProjectID: creation.ProjectID}}
	receipt, err = c.change(ctx, by, effect, func(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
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
	if effect.Selection.ProjectID != binding.ProjectID {
		return none, task.ErrNotFound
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
