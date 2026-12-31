package effect

import (
	"context"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxMessage = 8192

// admission checks one kind of change against the task and the folder as they are
// now, behind the turnstile, and completes the effect. A refusal stores nothing
// of the change.
type admission func(context.Context, *capability.HandoffGrant, *capability.HandoffEffect) (capability.HandoffScope, error)

// way finds the route that a change goes over, once it is known not to be stored.
type way func(context.Context) (capability.HandoffGrants, error)

// change stores and sends an effect once per operation ID. A stored one, also of
// an earlier run, only answers. over is nil for the route of the party. The errors
// are those of Create.
func (c *Capability) change(ctx context.Context, by capability.HandoffParty, effect capability.HandoffEffect, over way, admit admission) (none task.Receipt, err error) {
	if !task.ID(effect.OperationID) || effect.Action != task.Create && !task.ID(effect.DispatchID) ||
		effect.Action != task.Cancel && (!task.Text(effect.Message, maxMessage) || strings.TrimSpace(effect.Message) == "") {
		return none, task.ErrInvalid
	}
	if by.Caller == nil {
		return none, task.ErrUnavailable
	}
	if err := by.Caller(ctx); err != nil {
		return none, err
	}
	// Bind the project after the wait, under the same grant as dispatch.
	// The lifetime asks again before each provider write, including the turn
	// after a thread has already been created.
	var sending *capability.HandoffGrant
	release, err := c.d.Lifetime.Claim(effect.OperationID, func(ctx context.Context) error {
		if sending == nil {
			return task.ErrUnavailable
		}
		if allowed, err := c.d.Access.Covers(ctx, by, sending); err != nil || !allowed {
			return task.ErrUnavailable
		}
		if err := by.Caller(ctx); err != nil {
			return err
		}
		if !c.d.Clock.Now().Before(sending.ExpiresAt) {
			return task.ErrUnavailable
		}
		return nil
	})
	if err != nil {
		return none, err
	}
	defer release()
	// Ask the journal before the grant. A stored change must never be
	// reported as unsent, even if the grant has since been withdrawn.
	stored, err := c.d.Journal.Lookup(ctx, effect.OperationID)
	if err != nil {
		return none, task.ErrUnknown // An unreadable journal is never an empty one.
	}
	var receipt task.Receipt
	var grant *capability.HandoffGrant
	if stored != nil {
		if grant, err = c.replaying(ctx, by, stored, effect.Action); err != nil {
			return none, task.ErrUnknown
		}
		receipt, err = c.replay(ctx, grant, stored, effect)
	} else {
		if over != nil {
			if by.Grants, err = over(ctx); err != nil {
				return none, err
			}
		}
		receipt, grant, err = c.launch(ctx, by, effect, func(ctx context.Context, current *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
			sending = current
			return admit(ctx, current, effect)
		})
		// The turnstile is free. Even an unknown launch may have started.
		if grant != nil {
			c.d.Launched()
		}
	}
	if err != nil {
		return none, err
	}
	// The intent is stored, so a withheld answer must not read as a refusal.
	if c.d.Access.Disclose(ctx, by, grant) != nil {
		return none, task.ErrUnknown
	}
	return receipt, nil
}

// replay answers a stored operation over the reading client, which cannot send it
// again. An operation the grant does not show is neither run nor described.
func (c *Capability) replay(ctx context.Context, grant *capability.HandoffGrant, stored *repo.Operation, effect capability.HandoffEffect) (receipt task.Receipt, err error) {
	i := stored.Intent
	if !grant.Control || !c.visible(grant, i.Binding, i.Parent, i.Admission) {
		return task.Receipt{}, task.ErrUnknown
	}
	if i.Action != effect.Action || i.TaskID != effect.TaskID || i.Action == task.Create && !sameProject(i.Binding, effect.Selection.ProjectID) {
		return task.Receipt{}, task.ErrConflict
	}
	effect.Selection, effect.Expected = selected(i.Binding), i.Expected
	err = c.d.Lifetime.Read(ctx, capability.HandoffScope{Grant: grant, Turn: i.Admission.Current()}, func(ctx context.Context, turn capability.HandoffTurn, _ repo.SelectedJournal) error {
		receipt, err = turn.Apply(context.WithoutCancel(ctx), effect)
		return err
	})
	if err != nil && !errors.Is(err, task.ErrConflict) {
		// It is stored and may run. Why it cannot be told now is no refusal of it.
		return task.Receipt{}, task.ErrUnknown
	}
	return receipt, err
}

// launch checks and stores behind the turnstile, so what was checked still holds
// when the intent is stored. The grant is read again after the wait, and it is the
// one the answer is told under.
func (c *Capability) launch(ctx context.Context, by capability.HandoffParty, effect capability.HandoffEffect, admit admission) (none task.Receipt, grant *capability.HandoffGrant, err error) {
	// The wait for the turnstile is in the execution part of the call only: whoever
	// is inside may wait for Codex and hear of no Stop of this caller's connector.
	execution, cancel := c.d.Budget.Execution(ctx)
	release, err := c.d.Lifetime.Hold(execution)
	cancel()
	if err != nil {
		return none, nil, err
	}
	defer release()
	grant, err = c.d.Access.Enter(ctx, by)
	if err != nil {
		return none, nil, err
	}
	if !grant.Control {
		return none, nil, task.ErrUnsupported
	}
	turn, err := admit(ctx, grant, &effect)
	if err != nil {
		return none, nil, err
	}
	receipt, err := c.d.Lifetime.Dispatch(ctx, turn, effect)
	return receipt, grant, err
}

func selected(b task.Binding) task.Selection {
	return task.Selection{Provider: b.Provider, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
}

// unrouted is no saved route: a stored create is replayed over the binding it
// was stored with.
type unrouted struct{}

func (unrouted) Current(context.Context) (*capability.HandoffGrant, error) {
	return nil, task.ErrUnavailable
}

// replaying is the grant over which a stored operation is answered. That of a
// create is the one of its own binding, for which a Codex may be started.
func (c *Capability) replaying(ctx context.Context, by capability.HandoffParty, stored *repo.Operation, action task.Action) (*capability.HandoffGrant, error) {
	if action != task.Create {
		return c.d.Access.Current(ctx, by.Grants)
	}
	execution, cancel := c.d.Budget.Execution(ctx)
	defer cancel()
	return c.d.Access.Observing(execution, unrouted{}, stored.Intent.Binding, true)
}

// sameProject says that the asked ID names the project of a stored create: the
// one it is listed by, or the Codex ID it was stored under.
func sameProject(binding task.Binding, asked string) bool {
	return (publication.Candidate{Binding: binding}).ID() == asked || binding.ProjectID == asked
}
