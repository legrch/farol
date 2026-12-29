package computerroot_test

import (
	"context"
	"errors"

	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// durablePlanStore is the self-test and marker journal the boot self-test
// tests inject; the durable parent's own tests live with the self-test
// service.
type durablePlanStore struct {
	record               *state.SelfTestState
	admits, saves, loads int
	admitErr, saveErr    error
	afterLoad            func()
	marker               *state.SelfTestMarker
	markerAdmissions     int
}

func (s *durablePlanStore) AdmitSelfTestMarker(_ context.Context, marker *state.SelfTestMarker) (computerrepo.SelfTestMarkerAdmission, error) {
	s.markerAdmissions++
	if s.marker != nil {
		return computerrepo.SelfTestMarkerAdmission{Status: computerrepo.MutationExisting, Record: s.marker}, nil
	}
	s.marker = marker
	return computerrepo.SelfTestMarkerAdmission{Status: computerrepo.MutationAdmitted, Record: marker}, nil
}

func (s *durablePlanStore) LoadSelfTestMarker(context.Context, state.SelfTestBinding) (*state.SelfTestMarker, error) {
	return s.marker, nil
}

func (s *durablePlanStore) BeginSelfTestMarkerSettlement(context.Context, state.SelfTestBinding) error {
	return errors.New("not implemented in fixture")
}

func (s *durablePlanStore) FinishSelfTestMarker(context.Context, state.SelfTestBinding) error {
	return errors.New("not implemented in fixture")
}

func (s *durablePlanStore) AdmitSelfTest(_ context.Context, v *state.SelfTestState) (computerrepo.SelfTestAdmission, error) {
	s.admits++
	if s.admitErr != nil {
		return computerrepo.SelfTestAdmission{}, s.admitErr
	}
	if s.record != nil {
		return computerrepo.SelfTestAdmission{Status: computerrepo.MutationExisting, Record: s.record}, nil
	}
	s.record = v
	return computerrepo.SelfTestAdmission{Status: computerrepo.MutationAdmitted, Record: v}, nil
}

func (s *durablePlanStore) LoadSelfTest(context.Context, state.SelfTestBinding) (*state.SelfTestState, error) {
	s.loads++
	if s.afterLoad != nil {
		s.afterLoad()
	}
	return s.record, nil
}

func (s *durablePlanStore) SaveSelfTest(_ context.Context, v *state.SelfTestState) error {
	s.saves++
	if s.saveErr != nil {
		return s.saveErr
	}
	s.record = v
	return nil
}

// durablePlanFake passes every step under its original operation ID.
type durablePlanFake struct {
	ids   testplan.IDs
	calls int
}

func (p *durablePlanFake) IDs() testplan.IDs { return p.ids }

func (p *durablePlanFake) WorkspaceCheck(_ context.Context, name, operation string) selftest.Step {
	return p.step(name, operation)
}

func (p *durablePlanFake) step(name, id string) selftest.Step {
	p.calls++
	return selftest.Step{Name: name, Status: "pass", Operation: id}
}

func (p *durablePlanFake) Create(context.Context) selftest.Step {
	return p.step("scratch", p.ids.Run)
}

func (p *durablePlanFake) Write(context.Context) selftest.Step {
	return p.step("write", p.ids.Write)
}

func (p *durablePlanFake) Edit(context.Context) selftest.Step { return p.step("edit", p.ids.Edit) }

func (p *durablePlanFake) Observe(context.Context) selftest.Step {
	return p.step("mutation read", p.ids.Edit)
}

func (p *durablePlanFake) Cleanup(context.Context) selftest.Step {
	return p.step("cleanup", p.ids.Run)
}

func (p *durablePlanFake) Shell(_ context.Context, kind selftestsvc.ShellKind) selftest.Step {
	if kind == selftestsvc.ShellQuick {
		return p.step("shell", p.ids.Quick)
	}
	if kind == selftestsvc.ShellGitVersion {
		return p.step("git availability", p.ids.GitVersion)
	}
	return p.step("shell cancel", p.ids.Cancel)
}
