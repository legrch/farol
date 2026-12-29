package custody

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

// ReportCommand reports the page over the original scope. The caller cannot
// select a mark to withdraw.
type ReportCommand struct {
	Scope          connector.AppScope
	Attempt, Claim string
	Page           check.Page
}

type ReportResult struct {
	Outcome
	Withdrawn bool
}

// Report consumes the right to withdraw this mark on the first report.
// A lost claim or a replacement of this process cannot grant that right.
func (s *Service) Report(ctx context.Context, command ReportCommand) (*ReportResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	ctx = context.WithoutCancel(ctx)
	scope := command.Scope
	own := command.Attempt != "" && command.Attempt == s.attempt && scope.ChallengeSHA256 == s.challenge
	if own {
		s.attempt, s.challenge = "", ""
	}
	verdict := check.DecideVerification(command.Page, command.Claim, own, check.Withdrawal{})
	if verdict.Outcome == check.Observe {
		return &ReportResult{Outcome: s.done(ctx)}, nil
	}
	withdrawn := false
	if verdict.Inspect {
		var withdrawal Outcome
		withdrawal, withdrawn = s.clear(ctx, ClearCommand{Scope: scope, Separate: !verdict.Clear})
		changed := withdrawal.Status == Refused && withdrawal.Code == codeChanged
		verdict = check.DecideVerification(command.Page, command.Claim, own, check.Withdrawal{
			Changed: changed, Failed: withdrawal.Status != Done && !changed,
		})
	}
	if verdict.Outcome == check.Refused {
		return &ReportResult{Outcome: s.refused(ctx, verdict.Code), Withdrawn: withdrawn}, nil
	}
	return &ReportResult{Outcome: s.unknown(ctx, codeUnsettled)}, nil
}
