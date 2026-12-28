package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CheckQuery names the runtime the window shows.
type CheckQuery struct{ Runtime string }

// CheckResult is one judged health check. Refused is the code of one that is not
// healthy: with Evidence it is what the sample found, without it nothing is said
// about the runtime. The rest is set only of a healthy one.
type CheckResult struct {
	Refused  string
	Evidence bool
	State    Snapshot
	Ready    bool
	Verdict  connector.Verdict
	Polling  *client.TunnelPolling
}

// Check is one health check the owner asked for. The connection's owner says
// whether the runtime may be sampled and what the sample is worth. The counters
// are read only of a tunnel that is ready.
func (s *Service) Check(ctx context.Context, query CheckQuery) (*CheckResult, error) {
	judge := s.judged()
	if judge == nil {
		return &CheckResult{Refused: unjudged}, nil
	}
	admitted, err := judge.Admit(ctx, query.Runtime)
	if err != nil {
		return nil, err
	}
	if admitted.Refused != "" {
		return &CheckResult{Refused: admitted.Refused}, nil
	}
	owner := s.held()
	var answer CheckResult
	ready := owner != nil && owner.Ready(ctx)
	if ready {
		answer.Polling = owner.Polling(ctx)
	}
	answer.State = s.snapshot(owner)
	answer.Ready, answer.Verdict = sampled(answer.State, query.Runtime, ready)
	sample := connector.HealthSample{Runtime: query.Runtime, Seen: seen(answer.State), Ready: answer.Ready}
	if answer.Polling != nil {
		sample.Polled = answer.Polling.RuntimeGeneration
	}
	judged, err := judge.Judge(ctx, sample)
	if err != nil {
		return nil, err
	}
	if judged.Refused != "" {
		return &CheckResult{Refused: judged.Refused, Evidence: judged.Evidence}, nil
	}
	answer.Evidence = judged.Evidence
	return &answer, nil
}
