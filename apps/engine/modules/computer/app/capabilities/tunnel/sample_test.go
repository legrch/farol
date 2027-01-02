package tunnel

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestASampleIsJudgedByTheRuntimeItNames(t *testing.T) {
	code := 1
	for name, test := range map[string]struct {
		state tunnel.State
		ready bool
		want  connector.Verdict
	}{
		"healthy": {tunnel.State{
			Running:           true,
			RuntimeGeneration: "mine",
		}, true, connector.TransportHealthy},
		"not answering": {tunnel.State{
			Running:           true,
			RuntimeGeneration: "mine",
		}, false, connector.TransportUnreachable},
		"another runtime": {tunnel.State{
			Running:           true,
			RuntimeGeneration: "other",
		}, true, connector.TransportUnknown},
		"a known exit": {tunnel.State{
			RuntimeGeneration: "mine",
			Exit: &tunnel.Exit{
				Exited: true,
				Code:   &code,
			},
		}, false, connector.TransportExited},
		"an exit of unknown end": {tunnel.State{
			Running:           true,
			RuntimeGeneration: "mine",
			Exit:              &tunnel.Exit{},
		}, false, connector.TransportUnknown},
		"no runtime is not unknown": {tunnel.State{}, false, connector.TransportUnreachable},
		"another runtime, not answering": {tunnel.State{
			Running:           true,
			RuntimeGeneration: "other",
		}, false, connector.TransportUnknown},
	} {
		s := serve(t)
		s.owner.state, s.owner.ready = test.state, test.ready
		s.owned()
		if got, sampled := sampleOf(t.Context(), s.Capability, "mine"); !sampled || got != test.want {
			t.Fatal(name, got, sampled)
		}
	}
}

// The answer of a probe that its caller's end cut short is no evidence.
func TestAProbeCutShortIsNoSample(t *testing.T) {
	s := serve(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cut := &cutting{
		owner:  s.owner,
		cancel: cancel,
	}
	s.Capability.owner = cut
	if got, sampled := sampleOf(ctx, s.Capability, "mine"); sampled {
		t.Fatal(got)
	}
}

// cutting is an owner whose caller ends while it is probed.
type cutting struct {
	*owner
	cancel context.CancelFunc
}

func (c *cutting) Ready(context.Context) bool {
	c.cancel()
	return false
}
