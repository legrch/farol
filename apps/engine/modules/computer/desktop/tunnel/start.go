package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

var (
	_ capability.StartSamples = (*Adapter)(nil)
	// The owner a start runs is the one owner of this adapter.
	_ capability.StartTunnel = client.Tunnel(nil)
)

// Owner is the one tunnel owner of this host, for a start in this process. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (a *Adapter) Owner(host Host) (client.Tunnel, error) {
	owner, code := a.use(host)
	if code != "" {
		return nil, failure.New(failure.Refused, code)
	}
	return owner, nil
}

// Sample probes the running transport once and judges it as computer.tunnel.observe
// does. No sample is taken for a caller that stopped waiting: a probe it cut
// short says nothing about the runtime.
func (a *Adapter) Sample(ctx context.Context, runtimeGeneration string) (connector.Verdict, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	a.mutex.Lock()
	owner := a.owner
	a.mutex.Unlock()
	ready := owner != nil && owner.Ready(ctx)
	if ctx.Err() != nil {
		return "", false
	}
	_, verdict := sampled(a.state(owner), runtimeGeneration, ready)
	return connector.Verdict(value(verdict)), true
}

// Client is the tunnel as a start in this process runs it, over the adapter that
// the backend joins after its composition. Its owner is built by the first call
// that needs one, for the host the desktop named; until then nothing runs.
type Client struct {
	// Adapter answers the backend's one adapter, nil where none was joined.
	Adapter func() *Adapter
	// Host names the host; false until it is known.
	Host func() (Host, bool)
	// Unowned is the Stop before any owner was built: a client that was left may
	// live even then. It ends nothing. Nil asks nothing.
	Unowned func() error
}

var (
	_ capability.StartTunnel  = Client{}
	_ capability.StartSamples = Client{}
)

func (c Client) owner() (client.Tunnel, error) {
	adapter := c.Adapter()
	host, known := c.Host()
	if adapter == nil || !known {
		return nil, failure.New(failure.Refused, unusable)
	}
	return adapter.Owner(host)
}

// Probe asks a file for its version and command surface.
func (c Client) Probe(ctx context.Context, selection client.TunnelSelection) (*client.TunnelProbed, error) {
	owner, err := c.owner()
	if err != nil {
		return nil, err
	}
	return owner.Probe(ctx, selection)
}

// Verify confirms that the executable is still the selected file.
func (c Client) Verify(ctx context.Context, executable client.TunnelExecutable) error {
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
	adapter := c.Adapter()
	if adapter == nil {
		return nil
	}
	adapter.mutex.Lock()
	adapter.stops++
	owner := adapter.owner
	adapter.mutex.Unlock()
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
	adapter := c.Adapter()
	if adapter == nil {
		return
	}
	adapter.mutex.Lock()
	owner := adapter.owner
	adapter.mutex.Unlock()
	if owner != nil {
		owner.Closing(closing)
	}
}

// State is the owner's observation, from memory.
func (c Client) State() client.TunnelState { return c.Adapter().State() }

// Sample probes the running transport once.
func (c Client) Sample(ctx context.Context, runtimeGeneration string) (connector.Verdict, bool) {
	adapter := c.Adapter()
	if adapter == nil {
		return "", false
	}
	return adapter.Sample(ctx, runtimeGeneration)
}
