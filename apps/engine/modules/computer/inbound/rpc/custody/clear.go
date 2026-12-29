package custody

import (
	"context"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Clear reports what the page observed over this claim.
func (s *Server) Clear(ctx context.Context, in *computerv1.CustodyClear) (*computerv1.CustodyAnswer, error) {
	result, err := s.custody.Report(ctx, service.ReportCommand{Scope: scope(in.GetScope()), Attempt: in.GetAttempt(), Claim: in.GetClaim(),
		Page: check.Page{Dispatched: in.GetPage().GetDispatched(), Stage: in.GetPage().GetStage(), SignedOut: in.GetPage().GetSignedOut(), State: in.GetPage().GetState(), Code: in.GetPage().GetCode(), Acknowledged: in.GetPage().GetAcknowledged()}})
	if err != nil {
		return nil, err
	}
	out, err := s.answered(ctx, result.Outcome)
	if err != nil {
		return nil, err
	}
	out.Withdrawn = &result.Withdrawn
	return out, nil
}
