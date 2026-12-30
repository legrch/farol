package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CreateCommand carries the caller's own OperationID: a repeat with the same one
// is the same request.
type CreateCommand struct {
	OperationID, ProjectID, ExpectedRevision, Message string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// CreateResult names a dispatch only when Codex answered with its turn.
type CreateResult struct {
	TaskID, DispatchID string
	Accepted           bool
	Receipt            task.Receipt
}

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked. An error other than task.ErrUnknown or
// capability.ErrHandoffHeld says that this call stored nothing.
func (call oneCall) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	s := call.s
	effect := capability.HandoffEffect{Action: task.Create, OperationID: c.OperationID, TaskID: s.taskID(c.OperationID), Message: c.Message, Selection: task.Selection{ProjectID: c.ProjectID}}
	receipt, err := s.change(ctx, call.caller, effect, func(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
		return s.create(ctx, grant, effect, c.ExpectedRevision)
	})
	if err != nil {
		return nil, err
	}
	out := &CreateResult{TaskID: effect.TaskID, Accepted: true, Receipt: receipt}
	if receipt.State == task.Known {
		out.DispatchID = c.OperationID
	}
	return out, nil
}

func (c *Connector) Create(ctx context.Context, d CreateCommand) (*CreateResult, error) {
	return changed(ctx, c, d.DeadlineMillis, task.Create, func(ctx context.Context, calls calls) (*CreateResult, error) {
		return calls.Create(ctx, d)
	})
}

// taskID is derived, so that a repeat in another run names the same task.
func (s *Service) taskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + s.d.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// create admits a new task in the granted folder at the revision the caller saw.
func (s *Service) create(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect, revision string) (none capability.HandoffScope, err error) {
	binding := grant.Selection.Binding()
	if effect.Selection.ProjectID != binding.ProjectID {
		return none, task.ErrNotFound
	}
	if !grant.Capabilities.Create {
		return none, task.ErrUnsupported
	}
	if err := s.idle(ctx, grant); err != nil {
		return none, err
	}
	// True for this moment only: nothing keeps the folder at the revision.
	if head, err := s.d.Revisions.Head(ctx, binding.Writer); err != nil || head == "" {
		return none, task.ErrUnavailable
	} else if head != revision {
		return none, ErrRevision
	}
	admission := task.AdmissionBinding{OwnerID: s.d.Origin.OwnerID, TaskID: effect.TaskID, TaskEpoch: 1}
	for _, minted := range []*string{&admission.SessionID, &admission.ParticipantID, &admission.TurnID} {
		if *minted, err = s.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	effect.Selection = selected(binding)
	return scope(grant, admission), nil
}

// ErrRevision refuses a create for another revision than the folder is at.
var ErrRevision = errors.New("TASK_REVISION_CHANGED")
