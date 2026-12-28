package tunnel

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestASampleIsJudgedByTheRuntimeItNames(t *testing.T) {
	code := 1
	for name, test := range map[string]struct {
		state client.TunnelState
		ready bool
		want  connector.Verdict
	}{
		"healthy":                        {client.TunnelState{Running: true, RuntimeGeneration: "mine"}, true, connector.TransportHealthy},
		"not answering":                  {client.TunnelState{Running: true, RuntimeGeneration: "mine"}, false, connector.TransportUnreachable},
		"another runtime":                {client.TunnelState{Running: true, RuntimeGeneration: "other"}, true, connector.TransportUnknown},
		"a known exit":                   {client.TunnelState{RuntimeGeneration: "mine", Exit: &client.TunnelExit{Exited: true, Code: &code}}, false, connector.TransportExited},
		"an exit of unknown end":         {client.TunnelState{Running: true, RuntimeGeneration: "mine", Exit: &client.TunnelExit{}}, false, connector.TransportUnknown},
		"no runtime is not unknown":      {client.TunnelState{}, false, connector.TransportUnreachable},
		"another runtime, not answering": {client.TunnelState{Running: true, RuntimeGeneration: "other"}, false, connector.TransportUnknown},
	} {
		s := serve(t)
		s.owner.state, s.owner.ready = test.state, test.ready
		s.owned()
		if got, sampled := sampleOf(t.Context(), t, s.Service, "mine"); !sampled || got != test.want {
			t.Fatal(name, got, sampled)
		}
	}
}

// The answer of a probe that its caller's end cut short is no evidence.
func TestAProbeCutShortIsNoSample(t *testing.T) {
	s := serve(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cut := &cutting{owner: s.owner, cancel: cancel}
	s.Service.owner = cut
	if got, sampled := sampleOf(ctx, t, s.Service, "mine"); sampled {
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
