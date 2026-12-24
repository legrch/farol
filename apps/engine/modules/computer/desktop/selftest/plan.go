package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Steps are the service's plan steps over one connector slot and
// publication. They wire each effect to its owner and classify its error;
// the service decides every step.
type Steps struct {
	connector   Connector
	publication domain.Publication
}

var _ selftestsvc.Steps = Steps{}

// Steps returns the plan steps under publication.
func (c Connector) Steps(publication domain.Publication) Steps {
	return Steps{connector: c, publication: publication}
}

// Selected implements selftestsvc.Steps.
func (s Steps) Selected() bool {
	return s.connector.owner().Service != nil && s.connector.guarded(s.publication)
}

// Routed implements selftestsvc.Steps.
func (s Steps) Routed() bool {
	return s.connector.owner().Service != nil && s.connector.present() && s.connector.Slot.Attached()
}

// Confirm implements selftestsvc.Steps.
func (s Steps) Confirm(ctx context.Context) error {
	return s.connector.Bridge.Failure(s.connector.Confirm(ctx, s.connector.Slot.Execution()))
}

// Unavailable implements selftestsvc.Steps.
func (s Steps) Unavailable() error {
	return s.connector.Bridge.Failure(workspacect.StoreUnavailable())
}

// CreateScratch implements selftestsvc.Steps.
func (s Steps) CreateScratch(ctx context.Context, run *selftestsvc.Run, operation, workspace string) (*client.SelfTestOutcome, error) {
	out, err := s.connector.owner().CreateScratch(ctx, run, operation, workspace, s.publication)
	if err != nil {
		return nil, s.connector.Bridge.Failure(err)
	}
	if out == nil {
		return nil, nil
	}
	outcome := &client.SelfTestOutcome{OperationID: out.OperationID, Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt != nil}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome, nil
}

// Mutate implements selftestsvc.Steps.
func (s Steps) Mutate(ctx context.Context, run *selftestsvc.Run, operation, call string, edit bool) (*client.SelfTestOutcome, error) {
	out, err := s.connector.MutateFixture(ctx, run, operation, call, edit)
	if err != nil {
		return nil, s.connector.Bridge.Failure(err)
	}
	return s.connector.Bridge.Outcome(out), nil
}

// Observe implements selftestsvc.Steps.
func (s Steps) Observe(ctx context.Context, operation, workspace, path string) (*client.SelfTestOutcome, error) {
	out, err := mutationct.ConnectorObserve(s.connector.Mutations().Observe(ctx, mutationsvc.ObserveQuery{Slot: s.connector.Slot, OperationID: operation,
		Request: mutationsvc.ConnectorObservation{WorkspaceID: workspace, RelativePath: path}}))
	if err != nil {
		return nil, s.connector.Bridge.Failure(err)
	}
	return s.connector.Bridge.Outcome(out), nil
}

// Cleanup implements selftestsvc.Steps.
func (s Steps) Cleanup(ctx context.Context, run *selftestsvc.Run) (*client.SelfTestOutcome, error) {
	out, err := s.connector.owner().CleanupScratch(ctx, run, s.publication)
	if err != nil {
		return nil, s.connector.Bridge.Failure(err)
	}
	if out == nil {
		return nil, nil
	}
	outcome := &client.SelfTestOutcome{Phase: out.Phase, Publication: out.Publication}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome, nil
}

// Shell implements selftestsvc.Steps.
func (s Steps) Shell(kind selftestsvc.ShellKind, workspace, operation, call, cancelOperation string) (selftestsvc.ShellProcess, error) {
	check, err := s.connector.NewShell(workspace, operation, call, cancelOperation, kind)
	if err != nil {
		return nil, err
	}
	if s.connector.owner().Service == nil {
		return nil, storeUnavailable()
	}
	return check.process, nil
}

// checks is the slot's workspace checks over its route as it is now.
func (s Steps) checks() Checker {
	c := s.connector
	return c.Bridge.Checks(Workspace{Execution: c.Slot.Execution, Native: c.Route().Native,
		Select: func(ctx context.Context, workspace store.Workspace, binding peer.TaskBinding, kind authority.Capability, catalogue bool) (*workspacect.Contract, error) {
			route := c.Route()
			if catalogue {
				return route.Catalogue(ctx, workspace, binding)
			}
			return route.Contract(ctx, workspace, binding, kind)
		}})
}

// Bound implements selftestsvc.Steps.
func (s Steps) Bound(kind client.SelfTestCheckKind) bool { return s.checks().Bound(kind) }

// Check implements selftestsvc.Steps.
func (s Steps) Check(ctx context.Context, request client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	return s.checks().Check(ctx, request)
}
