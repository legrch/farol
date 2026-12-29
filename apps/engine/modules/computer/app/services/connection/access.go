package connection

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Guide gives back only a connection that the folder change took away.
type Guide struct{ owner *Service }

func NewGuide(owner *Service) Guide { return Guide{owner} }

var _ capability.GuideConnection = Guide{}

func (g Guide) OwnerStops() uint64 {
	g.owner.mu.lock()
	defer g.owner.mu.unlock()
	return g.owner.ownerStops
}

func (g Guide) ConfirmedStops() uint64 {
	g.owner.mu.lock()
	defer g.owner.mu.unlock()
	return g.owner.confirmedStops
}

func (g Guide) StopGuide(ctx context.Context) capability.GuideOutcome {
	result, err := g.owner.Stop(ctx, StopCommand{By: Change})
	if err != nil || result == nil {
		return capability.GuideOutcome{Status: "unknown"}
	}
	return guideAnswer(result.Outcome)
}

func (g Guide) StartGuide(ctx context.Context, ownerStops uint64) capability.GuideOutcome {
	result, err := g.owner.Start(ctx, StartCommand{Resume: true, ownerStops: &ownerStops})
	if err != nil || result == nil {
		return capability.GuideOutcome{Status: "unknown"}
	}
	return guideAnswer(result.Outcome)
}

func guideAnswer(out Outcome) capability.GuideOutcome {
	answer := capability.GuideOutcome{Status: "unknown", Code: out.Code}
	switch out.Status {
	case Done:
		answer.Status = "done"
		if out.Code != "" {
			answer.Status = "failed"
		}
	case Refused:
		answer.Status = "refused"
	}
	return answer
}

// PreviousRuntime identifies the live connector stopped by an addition or removal.
func (g Guide) PreviousRuntime() string {
	g.owner.mu.lock()
	defer g.owner.mu.unlock()
	return g.owner.previousRuntime
}
