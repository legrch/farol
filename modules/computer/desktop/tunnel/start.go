package tunnel

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

var (
	_ capability.StartSamples = (*Adapter)(nil)
	// The owner a start runs is the one owner of this adapter.
	_ capability.StartTunnel = client.Tunnel(nil)
)

// Owner is the one tunnel owner of this host, for a start in this process. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (a *Adapter) Owner(host Host) (client.Tunnel, error) {
	owner, _, code := a.use(wire.ComputerTunnelHost{Root: host.Root, Home: host.Home, Temp: host.Temp})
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
	_, verdict := judge(a.state(owner), runtimeGeneration, ready)
	return connector.Verdict(value(verdict)), true
}
