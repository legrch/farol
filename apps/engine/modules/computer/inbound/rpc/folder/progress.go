package folder

import (
	"context"

	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// ObserveGuide reads the named operation without consuming another ID.
func (s *Server) ObserveGuide(ctx context.Context, in *computerv1.FolderObserveGuideRequest) (*computerv1.FolderGuideAnswer, error) {
	if in.GetOperationId() == "" || s.guide == nil {
		return nil, invocation.ErrRequest
	}
	result, err := s.guide.ObserveGuide(ctx, guidesvc.ObserveGuideCommand{OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return progress(result.Answer), nil
}
