package selftest

import "context"

// StopAdmissionCommand stops admission of staged and parent work for good.
type StopAdmissionCommand struct{}

// StopAdmissionResult is empty: both admissions are closed.
type StopAdmissionResult struct{}

// StopAdmission is what must happen before the stage owner is closed: stage
// admission closes and the run is cancelled, then the parent is signalled.
// Neither step can fail.
func (v *Service) StopAdmission(ctx context.Context, _ StopAdmissionCommand) (*StopAdmissionResult, error) {
	_, _ = v.CloseStageAdmission(ctx, CloseStageAdmissionCommand{})
	_, _ = v.StopParent(ctx, StopParentCommand{})
	return &StopAdmissionResult{}, nil
}
