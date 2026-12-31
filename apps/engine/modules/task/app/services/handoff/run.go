package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// What one engine run composes the fronts of the handoff from, over its run.

// tasks is one lifetime for the participants of its connectors.
type tasks func(capability.HandoffCaller, capability.ProjectAccess) calls

// calls are the operations for one of those participants.
type calls interface {
	Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error)
	List(context.Context, ListQuery) (*ListResult, error)
	Status(context.Context, StatusQuery) (*StatusResult, error)
	Result(context.Context, ResultQuery) (*ResultResult, error)
	Operation(context.Context, OperationQuery) (*OperationResult, error)
	Create(context.Context, CreateCommand) (*CreateResult, error)
	Message(context.Context, MessageCommand) (*MessageResult, error)
	Continue(context.Context, ContinueCommand) (*ContinueResult, error)
	Stop(context.Context, StopCommand) (*StopResult, error)
}

// ownedTasks are the operations of one lifetime for its owner.
type ownedTasks interface {
	List(context.Context) ([]OwnedRow, error)
	Release(context.Context, ReleaseCommand) (*ReleaseResult, error)
	Stop(context.Context, OwnerStop) (*StopResult, error)
}

// RunDependencies are what one engine run composes the fronts from.
type RunDependencies struct {
	Rights task.HandoffRights
	Run    capability.HandoffRun
	Grants capability.HandoffGrants
	// Ways are for the owner's own operations over the same lifetime, nil without
	// them.
	Ways      capability.HandoffOwners
	Revisions clientport.Revisions
	Budget    capability.Budget
	Clock     clock.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// Run serves the handoff calls of one engine run. A nil one serves nothing.
type Run struct {
	rights task.HandoffRights
	run    capability.HandoffRun
	grants capability.HandoffGrants
	tasks  func() (tasks, error)
	owned  func() (ownedTasks, error)
	budget capability.Budget
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

// NewRun is nil without the right to see and without the owner's operations.
func NewRun(d RunDependencies) *Run {
	if !d.Rights.See && d.Ways == nil || d.Run == nil || d.Grants == nil || d.Revisions == nil || d.Budget == nil || d.Clock == nil || d.WithDeadline == nil {
		return nil
	}
	r := &Run{rights: d.Rights, run: d.Run, grants: d.Grants, budget: d.Budget, within: d.WithDeadline}
	r.tasks = func() (tasks, error) {
		parts, err := d.Run.Open()
		if err != nil {
			return nil, err
		}
		s, err := New(d.dependencies(parts))
		if err != nil {
			return nil, err
		}
		s.rights, s.within = r.rights, r.within
		return func(caller capability.HandoffCaller, project capability.ProjectAccess) calls {
			return forCaller(s, capability.HandoffParty{Caller: caller, Project: project, Grants: s.d.Grants})
		}, nil
	}
	if d.Ways != nil {
		r.owned = func() (ownedTasks, error) {
			parts, err := d.Run.Open()
			if err != nil {
				return nil, err
			}
			return newOwner(d.dependencies(parts), d.Ways)
		}
	}
	return r
}

func (d RunDependencies) dependencies(p *capability.HandoffParts) bound {
	return bound{Origin: p.Origin, Journal: p.Journal, Lifetime: p.Lifetime, Grants: d.Grants, Access: p.Access, Observation: p.Observation,
		Effects: p.Effects, Revisions: d.Revisions, Clock: d.Clock}
}
