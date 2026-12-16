package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
)

// beginSelfTestStage only reserves the gate. It does not authorize, admit or
// execute a mutation. The caller must already own the original admitted attempt.
func (s *SettingsMutationIngress) beginSelfTestStage(ctx context.Context, operation string) (*selftestsvc.Stage, error) {
	return s.beginSelfTestStageBound(ctx, operation, "")
}

func (s *SettingsMutationIngress) beginSelfTestStageForWorkspace(ctx context.Context, operation, workspace string) (*selftestsvc.Stage, error) {
	if workspace == "" {
		return nil, workspacect.StoreUnavailable()
	}
	return s.beginSelfTestStageBound(ctx, operation, workspace)
}

func (s *SettingsMutationIngress) beginSelfTestStageBound(ctx context.Context, operation, workspace string) (*selftestsvc.Stage, error) {
	if s == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.selftest.BeginStage(ctx, selftestsvc.BeginStageCommand{OperationID: operation, Workspace: workspace})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Stage, nil
}

// withSelfTestStage remains a synchronous fixture for the existing gate tests.
func (s *SettingsMutationIngress) withSelfTestStage(ctx context.Context, operation string, use func(context.Context, int, port.Root) error, finish func(error) error) error {
	if use == nil || finish == nil {
		return workspacect.StoreUnavailable()
	}
	lease, err := s.beginSelfTestStage(ctx, operation)
	if err != nil {
		return err
	}
	defer lease.Release()
	err = lease.Run(use)
	if err == selftestsvc.ErrUnavailable {
		err = workspacect.StoreUnavailable()
	}
	return finish(err)
}

// waitSelfTestStage joins terminal persistence after the native owner has
// returned. It never holds the ledger lock while waiting.
func (s *SettingsMutationIngress) waitSelfTestStage() {
	if s != nil {
		_, _ = s.selftest.WaitStage(context.Background(), selftestsvc.WaitStageCommand{})
	}
}

// closeSelfTestCustody is called after closing admission and joining the run.
// It releases only the original descriptor; it never retries a filesystem effect.
func (s *SettingsMutationIngress) closeSelfTestCustody() error {
	if s == nil {
		return nil
	}
	_, err := s.selftest.CloseCustody(context.Background(), selftestsvc.CloseCustodyCommand{})
	return err
}

// closeSelfTestStageAdmission must precede the owner join. The same lock
// makes a later begin impossible before waitSelfTestStage observes stageDone.
func (s *SettingsMutationIngress) closeSelfTestStageAdmission() {
	if s != nil {
		_, _ = s.selftest.CloseStageAdmission(context.Background(), selftestsvc.CloseStageAdmissionCommand{})
	}
}
