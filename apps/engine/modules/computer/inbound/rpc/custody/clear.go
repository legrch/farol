package custody

import (
	"context"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

// Clear reports what the page observed over this claim.
func (s *Server) Clear(ctx context.Context, in *computerv1.CustodyClear) (*computerv1.CustodyAnswer, error) {
	page := in.GetPage()
	// Only an explicit false can withdraw a granted claim.
	dispatched := page.GetDispatched() || (in.GetClaim() == "done" && (page == nil || page.Dispatched == nil))
	result, err := s.custody.Report(ctx, service.ReportCommand{Scope: scope(in.GetScope()), Attempt: in.GetAttempt(), Claim: in.GetClaim(),
		Page: check.Page{Dispatched: dispatched, Stage: page.GetStage(), SignedOut: page.GetSignedOut(), State: page.GetState(), Code: page.GetCode(), Acknowledged: page.GetAcknowledged()}})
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
