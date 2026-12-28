package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var withdrawing = invocation.Call[wire.Empty, *computerv1.FolderWithdrawAnswer]{
	Request: "Empty", Response: "FolderWithdrawAnswer", Ended: ended[wire.Empty],
}

// Withdraw withdraws the evidence of the folders that are gone, under the
// reservation of the authority. Where another holds it nothing is asked of the
// owner of the folders.
func (s *Server) Withdraw(ctx context.Context, _ *computerv1.FolderWithdrawRequest) (*computerv1.FolderWithdrawAnswer, error) {
	result := &service.WithdrawResult{Outcome: service.Outcome{Status: service.Refused, Code: rules.CodeAuthority}}
	if release, held := s.admitted.Reserve(ctx); held {
		var err error
		result, err = func() (*service.WithdrawResult, error) {
			defer release()
			return s.folders.Withdraw(ctx, service.WithdrawCommand{Facts: s.admitted.Facts()})
		}()
		if err != nil {
			return nil, err
		}
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.FolderWithdrawAnswer{Status: statuses[result.Status], Code: optional(result.Code), State: state,
		Settled: result.Settled, Vanished: uint32(result.Vanished), Withdrawn: result.Withdrawn, Unmeasured: result.Unmeasured}
	for _, drift := range result.Drifts {
		out.Drifts = append(out.Drifts, string(drift))
	}
	return out, nil
}
