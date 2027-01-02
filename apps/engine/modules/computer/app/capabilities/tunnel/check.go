package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Check is one health check the owner asked for. The connection's owner says
// whether the runtime may be sampled and what the sample is worth. The counters
// are read only of a tunnel that is ready.
func (c *Capability) Check(ctx context.Context, runtime string) (*tunnel.Check, error) {
	judge := c.Judged()
	if judge == nil {
		return &tunnel.Check{Refused: tunnel.CodeUnjudged}, nil
	}
	admitted, err := judge.Admit(ctx, runtime)
	if err != nil {
		return nil, err
	}
	if admitted.Refused != "" {
		return &tunnel.Check{Refused: admitted.Refused}, nil
	}
	owner := c.held()
	var answer tunnel.Check
	ready := owner != nil && owner.Ready(ctx)
	if ready {
		answer.Polling = owner.Polling(ctx)
	}
	answer.State = c.Snapshot()
	answer.Ready, answer.Verdict = sampled(answer.State, runtime, ready)
	sample := connector.HealthSample{
		Runtime: runtime,
		Seen:    seen(answer.State),
		Ready:   answer.Ready,
	}
	if answer.Polling != nil {
		sample.Polled = answer.Polling.RuntimeGeneration
	}
	judged, err := judge.Judge(ctx, sample)
	if err != nil {
		return nil, err
	}
	if judged.Refused != "" {
		return &tunnel.Check{
			Refused:  judged.Refused,
			Evidence: judged.Evidence,
		}, nil
	}
	answer.Evidence = judged.Evidence
	return &answer, nil
}
