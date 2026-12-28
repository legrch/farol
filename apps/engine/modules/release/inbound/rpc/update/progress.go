package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var progressing = completing[wire.ReleaseUpdateProgress]("ReleaseUpdateProgress")

// maximumBytes is the largest count a host number holds exactly.
const maximumBytes = 1<<53 - 1

// Progress observes a taken download. Nothing is queued here: the rules limit how
// often a value is published and the updater keeps one unread observation.
func (s *Server) Progress(ctx context.Context, in *releasev1.UpdateProgress) (*releasev1.UpdateCompleted, error) {
	observed, ok := observation(in)
	if !ok {
		return nil, errRequest
	}
	updater, err := s.updater.Opened()
	if err != nil {
		return nil, err
	}
	result, err := updater.Progress(ctx, owner.ProgressCommand{Effect: in.GetEffect(), Progress: observed})
	if err != nil {
		return nil, err
	}
	if result.Rejection != rules.Applied {
		return nil, errNotOutstanding
	}
	return &releasev1.UpdateCompleted{}, nil
}

// observation has both counts while transferring and none while verifying.
func observation(in *releasev1.UpdateProgress) (rules.Progress, bool) {
	out := rules.Progress{Stage: rules.Stage(in.GetStage())}
	if out.Stage == rules.Verifying {
		return out, in.ReceivedBytes == nil && in.TotalBytes == nil
	}
	if in.ReceivedBytes == nil || in.TotalBytes == nil {
		return out, false
	}
	out.ReceivedBytes, out.TotalBytes = int64(in.GetReceivedBytes()), int64(in.GetTotalBytes())
	return out, in.GetReceivedBytes() <= maximumBytes && in.GetTotalBytes() <= maximumBytes
}
