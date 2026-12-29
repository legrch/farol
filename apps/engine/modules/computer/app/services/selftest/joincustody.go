package selftest

import "context"

// JoinCustodyCommand joins the stopped work and closes what it kept.
type JoinCustodyCommand struct{}

// JoinCustodyResult is empty; the error joins the closes' errors.
type JoinCustodyResult struct{}

// JoinCustody is what must happen after the stage owner is closed: the stage
// is joined, then the parent, and only then the run's custody is closed.
// Neither join can fail.
func (v *Service) JoinCustody(ctx context.Context, _ JoinCustodyCommand) (*JoinCustodyResult, error) {
	_, _ = v.WaitStage(ctx, WaitStageCommand{})
	_, _ = v.WaitParent(ctx, WaitParentCommand{})
	_, err := v.CloseCustody(ctx, CloseCustodyCommand{})
	return &JoinCustodyResult{}, err
}
