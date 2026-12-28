package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// liveSteps are the plan steps over one connector slot and publication. They
// wire each effect to its owner and classify its error; the plan owner decides
// every step.
type liveSteps struct {
	connector   Connector
	publication connector.Publication
}

// Steps returns the plan steps under publication.
func (c Connector) Steps(publication connector.Publication) Steps {
	return liveSteps{connector: c, publication: publication}
}

func (s liveSteps) Selected() bool {
	return s.connector.scratch().Service != nil && s.connector.guarded(s.publication)
}

func (s liveSteps) Routed() bool {
	return s.connector.scratch().Service != nil && s.connector.present() && s.connector.Slot.Attached()
}

func (s liveSteps) Confirm(ctx context.Context) error {
	return s.connector.failure(s.connector.confirm(ctx))
}

func (s liveSteps) Unavailable() error { return s.connector.failure(s.connector.unavailable()) }

func (s liveSteps) CreateScratch(ctx context.Context, run *Run, operation, workspace string) (*selftest.Outcome, error) {
	out, err := s.connector.CreateScratch(ctx, run, operation, workspace, s.publication)
	if err != nil {
		return nil, s.connector.failure(err)
	}
	if out == nil {
		return nil, nil
	}
	return &selftest.Outcome{OperationID: out.OperationID, Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt, FailureCode: out.FailureCode}, nil
}

func (s liveSteps) Mutate(ctx context.Context, run *Run, operation, call string, edit bool) (*selftest.Outcome, error) {
	out, err := s.connector.MutateFixture(ctx, run, operation, call, edit)
	if err != nil {
		return nil, s.connector.failure(err)
	}
	return out, nil
}

func (s liveSteps) Observe(ctx context.Context, operation, workspace, path string) (*selftest.Outcome, error) {
	out, err := s.connector.Files.Observe(ctx, operation, workspace, path)
	if err != nil {
		return nil, s.connector.failure(err)
	}
	return out, nil
}

func (s liveSteps) Cleanup(ctx context.Context, run *Run) (*selftest.Outcome, error) {
	out, err := s.connector.CleanupScratch(ctx, run, s.publication)
	if err != nil {
		return nil, s.connector.failure(err)
	}
	if out == nil {
		return nil, nil
	}
	return &selftest.Outcome{Phase: out.Phase, Publication: out.Publication, FailureCode: out.FailureCode}, nil
}

func (s liveSteps) Shell(kind ShellKind, workspace, operation, call, cancelOperation string) (ShellProcess, error) {
	check, err := s.connector.NewShell(workspace, operation, call, cancelOperation, kind)
	if err != nil {
		return nil, err
	}
	if s.connector.scratch().Service == nil {
		return nil, s.connector.unavailable()
	}
	return check, nil
}

func (s liveSteps) Bound(kind client.SelfTestCheckKind) bool {
	return s.connector.Checks().Bound(kind)
}

func (s liveSteps) Check(ctx context.Context, request client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	return s.connector.Checks().Check(ctx, request)
}
