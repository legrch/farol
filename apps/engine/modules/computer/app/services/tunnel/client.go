package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

var (
	// The owner a start runs is the one owner of this service.
	_ capability.StartTunnel  = client.Tunnel(nil)
	_ capability.StartTunnel  = Client{}
	_ capability.StartSamples = Client{}
)

// Client is the tunnel as a start in this process runs it, over the service that
// the backend joins after its composition. Its owner is built by the first call
// that needs one, for the host the desktop named; until then nothing runs.
type Client struct {
	// Service answers the backend's one service, nil where none was joined.
	Service func() *Service
	// Host names the host; false until it is known.
	Host func() (Host, bool)
	// Unowned is the Stop before any owner was built: a client that was left may
	// live even then. It ends nothing. Nil asks nothing.
	Unowned func() error
}

func (c Client) owner() (client.Tunnel, error) {
	service := c.Service()
	host, known := c.Host()
	if service == nil || !known {
		return nil, failure.New(failure.Refused, unusable)
	}
	owner, code := service.use(host)
	if code != "" {
		return nil, failure.New(failure.Refused, code)
	}
	return owner, nil
}

// Probe asks a file for its version and command surface.
func (c Client) Probe(ctx context.Context, selection tunnel.Selection) (*tunnel.Probed, error) {
	owner, err := c.owner()
	if err != nil {
		return nil, err
	}
	return owner.Probe(ctx, selection)
}

// SampleHealth runs the same judged check as the desktop.
func (c Client) SampleHealth(ctx context.Context, runtime string) (*tunnel.Polling, string) {
	service := c.Service()
	if service == nil {
		return nil, unjudged
	}
	answer, err := service.Check(ctx, CheckQuery{Runtime: runtime})
	if err != nil {
		return nil, unjudged
	}
	return answer.Polling, answer.Refused
}

// Verify confirms that the executable is still the selected file.
func (c Client) Verify(ctx context.Context, executable tunnel.Executable) error {
	owner, err := c.owner()
	if err != nil {
		return err
	}
	return owner.Verify(ctx, executable)
}

// Configure writes the client's profile.
func (c Client) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	owner, err := c.owner()
	if err != nil {
		return err
	}
	return owner.Configure(ctx, configuration)
}

// Doctor checks the written profile.
func (c Client) Doctor(ctx context.Context, doctor client.TunnelDoctor) error {
	owner, err := c.owner()
	if err != nil {
		return err
	}
	return owner.Doctor(ctx, doctor)
}

// Start starts the client once.
func (c Client) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	owner, err := c.owner()
	if err != nil {
		return nil, err
	}
	return owner.Start(ctx, start)
}

// Stop ends the tunnel. Without an owner there is none to end, and Unowned
// answers for one that was left.
func (c Client) Stop() error {
	service := c.Service()
	if service == nil {
		return nil
	}
	service.mutex.lock()
	service.stops++
	owner := service.owner
	service.mutex.unlock()
	switch {
	case owner != nil:
		return owner.Stop()
	case c.Unowned != nil:
		return c.Unowned()
	}
	return nil
}

// Left proves that no client of an earlier owner runs. Before the desktop named
// the host there is no owner to ask, and Unowned asks the same lock: it refuses
// whoever holds it, and signals nobody.
func (c Client) Left(ctx context.Context) error {
	if _, known := c.Host(); !known && c.Unowned != nil {
		return c.Unowned()
	}
	owner, err := c.owner()
	if err != nil {
		return err
	}
	return owner.Left(ctx)
}

// Closing says that the tunnel is about to be ended, or is not after all.
func (c Client) Closing(closing bool) {
	if owner := c.Service().held(); owner != nil {
		owner.Closing(closing)
	}
}

// State is the owner's observation, from memory.
func (c Client) State() tunnel.State {
	owner := c.Service().held()
	if owner == nil {
		return tunnel.State{}
	}
	return owner.State()
}

// Sample probes the running transport once.
func (c Client) Sample(ctx context.Context, runtimeGeneration string) (connector.Verdict, bool) {
	service := c.Service()
	if service == nil {
		return "", false
	}
	sample, err := service.Sample(ctx, SampleQuery{Runtime: runtimeGeneration})
	if err != nil {
		return "", false
	}
	return sample.Verdict, sample.Taken
}

// Judge names who judges what the desktop asks, nil for nobody. Until then,
// and where there is none, a choice of a client and a health check are refused.
func Judge(s *Service, by capability.TunnelJudge) {
	s.mutex.lock()
	defer s.mutex.unlock()
	s.judge = by
}

func (s *Service) judged() capability.TunnelJudge {
	s.mutex.lock()
	defer s.mutex.unlock()
	return s.judge
}

// held is the owner, nil before one is built and where there is no service.
func (s *Service) held() client.Tunnel {
	if s == nil {
		return nil
	}
	s.mutex.lock()
	defer s.mutex.unlock()
	return s.owner
}

func (s *Service) reported(report tunnel.Report) { s.queue.push(item{report: &report}) }
