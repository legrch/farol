package effect

import (
	"context"
	"errors"
	"strings"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxMessage = 8192

// admission checks one kind of change against the task and the folder as they are
// now, behind the turnstile, and completes the effect. A refusal stores nothing
// of the change.
type admission func(context.Context, task.Client, *capabilityport.HandoffGrant, *capabilityport.HandoffEffect) (capabilityport.HandoffScope, error)

// way finds the route that a change goes over, once it is known not to be stored,
// and the binding that the grant of that route has to be of.
type way func(context.Context) (capabilityport.HandoffGrants, task.Binding, error)

// change stores and sends an effect once per operation ID. A stored one, also of
// an earlier run, only answers. over is nil for that of the stored task, and for a
// party with a way of its own. It answers the grant that the change went over
// too. The errors are those of Create.
func (c *Capability) change(ctx context.Context, by capabilityport.HandoffParty, effect capabilityport.HandoffEffect, over way, admit admission) (none task.Receipt, granted *capabilityport.HandoffGrant, err error) {
	if !task.ID(effect.OperationID) || effect.Action != task.Create && !task.ID(effect.DispatchID) ||
		effect.Action != task.Cancel && (!task.Text(effect.Message, maxMessage) || strings.TrimSpace(effect.Message) == "") {
		return none, nil, domain.ErrInvalid
	}
	if by.Caller == nil || !by.OwnWay && !by.Client.Valid() {
		return none, nil, domain.ErrUnavailable
	}
	if err := by.Caller(ctx); err != nil {
		return none, nil, err
	}
	// Bind the project after the wait, under the same grant as dispatch.
	// The lifetime asks again before each provider write, including the turn
	// after a thread has already been created.
	var sending *capabilityport.HandoffGrant
	release, err := c.d.Lifetime.Claim(capabilityport.ClaimParams{
		OperationID: effect.OperationID,
		Caller: func(ctx context.Context) error {
			if sending == nil {
				return domain.ErrUnavailable
			}
			if allowed, err := c.d.Access.Covers(ctx, capabilityport.CoversParams{
				Party: by,
				Grant: sending,
			}); err != nil || !allowed {
				return domain.ErrUnavailable
			}
			if err := by.Caller(ctx); err != nil {
				return err
			}
			if !c.d.Clock.Now().Before(sending.ExpiresAt) {
				return domain.ErrUnavailable
			}
			return nil
		},
	})
	if err != nil {
		return none, nil, err
	}
	defer release()
	// Ask the journal before the grant. A stored change must never be
	// reported as unsent, even if the grant has since been withdrawn.
	stored, err := c.d.Journal.FindOperation(ctx, effect.OperationID)
	if err != nil {
		return none, nil, domain.ErrUnknown // An unreadable journal is never an empty one.
	}
	var receipt task.Receipt
	var grant *capabilityport.HandoffGrant
	if stored != nil {
		// A hidden operation can have run. Never replay it or describe its grant.
		if !by.OwnWay && !by.Client.Owns(stored.Intent.Admission) {
			return none, nil, domain.ErrUnknown
		}
		// A party learns nothing of a folder that is hidden from it, and no Codex
		// is looked for or started for one.
		if !by.OwnWay {
			window := c.d.Budget.Execution(ctx)
			execution, cancel := window.Context, window.Cancel
			_, err := c.d.Access.Reading(execution, capabilityport.ReadingParams{
				Party:   by,
				Binding: stored.Intent.Binding,
			})
			cancel()
			if err != nil {
				return none, nil, domain.ErrUnknown
			}
		}
		if grant, err = c.replaying(ctx, by, stored, effect.Action); err != nil {
			return none, nil, domain.ErrUnknown
		}
		receipt, err = c.replay(ctx, grant, stored, effect)
		// A conflict is an answer about the stored operation too.
		if errors.Is(err, domain.ErrConflict) && c.d.Access.Disclose(ctx, capabilityport.DiscloseParams{
			Party: by,
			Grant: grant,
		}) != nil {
			err = domain.ErrUnknown
		}
	} else {
		if over == nil && !by.OwnWay {
			over = c.stored(by, effect)
		}
		var bound task.Binding
		if over != nil {
			if by.Grants, bound, err = over(ctx); err != nil {
				return none, nil, err
			}
		}
		receipt, grant, err = c.launch(ctx, by, effect, func(ctx context.Context, client task.Client, current *capabilityport.HandoffGrant, effect *capabilityport.HandoffEffect) (capabilityport.HandoffScope, error) {
			sending = current
			if bound != (task.Binding{}) && !current.Selection.Binding().Same(bound) {
				return capabilityport.HandoffScope{}, domain.ErrIdentity
			}
			return admit(ctx, client, current, effect)
		})
		// The turnstile is free. Even an unknown launch may have started.
		if grant != nil {
			c.d.Launches.Launched()
		}
	}
	if err != nil {
		return none, nil, err
	}
	// The intent is stored, so a withheld answer must not read as a refusal.
	if c.d.Access.Disclose(ctx, capabilityport.DiscloseParams{
		Party: by,
		Grant: grant,
	}) != nil {
		return none, nil, domain.ErrUnknown
	}
	return receipt, grant, nil
}

// replay answers a stored operation over the reading client, which cannot send it
// again. An operation the grant does not show is neither run nor described.
func (c *Capability) replay(ctx context.Context, grant *capabilityport.HandoffGrant, stored *repoport.OperationRecord, effect capabilityport.HandoffEffect) (receipt task.Receipt, err error) {
	i := stored.Intent
	if !grant.Control || !c.visible(grant, i.Binding, i.Parent, i.Admission) {
		return task.Receipt{}, domain.ErrUnknown
	}
	if i.Action != effect.Action || i.TaskID != effect.TaskID || i.Action == task.Create && !sameProject(i.Binding, effect.Selection.ProjectID) {
		return task.Receipt{}, domain.ErrConflict
	}
	effect.Selection, effect.Expected = selected(i.Binding), i.Expected
	err = c.d.Lifetime.Read(ctx, capabilityport.HandoffScope{
		Grant: grant,
		Turn:  i.Admission.Current(),
	}, func(ctx context.Context, turn capabilityport.HandoffTurn, _ capabilityport.SelectedJournal) error {
		receipt, err = turn.Apply(context.WithoutCancel(ctx), effect)
		return err
	})
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		// It is stored and may run. Why it cannot be told now is no refusal of it.
		return task.Receipt{}, domain.ErrUnknown
	}
	return receipt, err
}

// launch checks and stores behind the turnstile, so what was checked still holds
// when the intent is stored. The grant is read again after the wait, and it is the
// one the answer is told under.
func (c *Capability) launch(ctx context.Context, by capabilityport.HandoffParty, effect capabilityport.HandoffEffect, admit admission) (none task.Receipt, grant *capabilityport.HandoffGrant, err error) {
	// The wait for the turnstile is in the execution part of the call only: whoever
	// is inside may wait for Codex and hear of no Stop of this caller's connector.
	window := c.d.Budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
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
		return none, nil, domain.ErrUnsupported
	}
	turn, err := admit(ctx, by.Client, grant, &effect)
	if err != nil {
		return none, nil, err
	}
	receipt, err := c.d.Lifetime.Dispatch(ctx, capabilityport.DispatchParams{
		Scope:  turn,
		Effect: effect,
	})
	return receipt, grant, err
}

func selected(b task.Binding) task.Selection {
	return task.Selection{
		Provider:    b.Provider,
		ProjectID:   b.ProjectID,
		WorkspaceID: b.WorkspaceID,
		ModelAlias:  b.ModelAlias,
		Effort:      b.Effort,
	}
}

// replaying is the grant over which a stored operation is answered: that of the
// party's own way, and else the one of the operation's binding. A Codex may be
// started for it, except by a stop.
func (c *Capability) replaying(ctx context.Context, by capabilityport.HandoffParty, stored *repoport.OperationRecord, action task.Action) (*capabilityport.HandoffGrant, error) {
	if by.OwnWay {
		return c.d.Access.Current(ctx, by.Grants)
	}
	window := c.d.Budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	return c.d.Access.Observing(execution, capabilityport.ObservingParams{
		Route:   by.Grants,
		Binding: stored.Intent.Binding,
		Begin:   action != task.Cancel,
	})
}

// sameProject says that the asked ID names the project of a stored create: the
// one it is listed by, or the Codex ID it was stored under.
func sameProject(binding task.Binding, asked string) bool {
	return (publication.Candidate{Binding: binding}).ID() == asked || binding.ProjectID == asked
}
