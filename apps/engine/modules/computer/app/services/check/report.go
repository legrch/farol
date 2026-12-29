package check

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

type Reporter interface {
	Observe(context.Context, string) (Observation, error)
	RefuseBeforeDispatch(context.Context, string) (domain.Entry, error)
}

type ReportResult struct {
	Entry    domain.Entry
	Decision check.Decision
}

// Report checks the journal before publishing a refusal. The store checks
// the transition again at publication, so a concurrent arm always wins.
func Report(ctx context.Context, owner Reporter, id string, page check.Page) (ReportResult, error) {
	seen, err := owner.Observe(ctx, id)
	if err != nil {
		return ReportResult{}, err
	}
	phase := seen.Entry.Phase
	verdict := check.DecideAttempt(page, phase != domain.Claimed && phase != domain.Prepared)
	if verdict.Outcome != check.Refused {
		return ReportResult{Entry: seen.Entry, Decision: verdict}, nil
	}
	entry, err := owner.RefuseBeforeDispatch(ctx, id)
	if err != nil || entry.Phase != domain.RefusedBeforeSend {
		return ReportResult{}, domain.ErrUnknown
	}
	return ReportResult{Entry: entry, Decision: verdict}, nil
}
