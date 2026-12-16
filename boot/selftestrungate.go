package boot

import (
	"context"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
)

// selfTestRunLease is the self-test service's whole-run fence: an internal
// exclusion token, not authority to touch a workspace. The selected
// operations still acquire their ordinary authority.
type selfTestRunLease = selftestsvc.Run

func (s *SettingsMutationIngress) beginSelfTestRun(ctx context.Context, operation, workspace string) (*selfTestRunLease, error) {
	if s == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.selftest.BeginRun(ctx, selftestsvc.BeginRunCommand{OperationID: operation, Workspace: workspace})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Run, nil
}

// abandonSelfTestRun never removes a fixture or settles a journal entry. A
// run that reached admission retains its fence until an actual cleanup owner
// exists.
func (s *SettingsMutationIngress) abandonSelfTestRun(run *selfTestRunLease) error {
	if s == nil || run == nil {
		return workspacect.StoreUnavailable()
	}
	if _, err := s.selftest.AbandonRun(context.Background(), selftestsvc.AbandonRunCommand{Run: run}); err != nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}
