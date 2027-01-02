// Package tunnel owns the connector's tunnel client of this process: the one
// owner of its host, the owner's health check, and the calls through which a
// start in this process runs the tunnel. Its owner is built by the first call
// that needs one, for the host the desktop named; until then nothing runs.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

var (
	// The owner a start runs is the one owner of this capability.
	_ capabilityport.StartTunnel      = clientport.Tunnel(nil)
	_ capabilityport.StartTunnel      = (*Capability)(nil)
	_ capabilityport.StartSamples     = (*Capability)(nil)
	_ capabilityport.ConnectionHealth = (*Capability)(nil)
	_ capabilityport.FolderConnector  = (*Capability)(nil)
	_ capabilityport.TunnelOwner      = (*Capability)(nil)
)

// Build makes the one tunnel owner of a backend.
type Build func(tunnel.Host, func(tunnel.Report)) (clientport.Tunnel, error)

// Deps are what the tunnel's owner is composed over.
type Deps struct {
	Build Build
	// Held reports that a client, or what it started, holds the client's lock in
	// the folder. It looks once, waits for nothing and signals nothing.
	Held func(root string) bool
	// UnownedAt is the Stop before any owner was built: a client that was left
	// may live even then. It ends nothing. Nil asks nothing.
	UnownedAt func(root string) error
}

// Capability holds one backend's tunnel owner.
type Capability struct {
	deps Deps
	// directory is the client's folder and desktop names what it is given. Place
	// sets both once, before anything is served.
	directory string
	desktop   capabilityport.Admissions

	mutex gate.Lock
	owner clientport.Tunnel
	host  tunnel.Host
	judge capabilityport.TunnelJudge
	// report takes the reports of the owner built.
	report func(tunnel.Report)
	// stops counts the Stops received.
	stops uint64
	shut  bool

	// snapshots orders the states answered: a higher revision is a later one.
	// It is taken before mutex.
	snapshots gate.Lock
	revision  uint64
}

// New serves the owner that build makes once the desktop names its host.
func New(deps Deps) *Capability {
	return &Capability{
		deps:      deps,
		report:    func(tunnel.Report) {},
		mutex:     gate.New(),
		snapshots: gate.New(),
	}
}

// held is the owner, nil before one is built.
func (c *Capability) held() clientport.Tunnel {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.owner
}

// hosted is what the tunnel client runs in, false until the desktop named it.
func (c *Capability) hosted() (tunnel.Host, bool) {
	if c.desktop == nil {
		return tunnel.Host{Root: c.directory}, false
	}
	home, temp, named := c.desktop.Facts().Directories()
	return tunnel.Host{
		Root: c.directory,
		Home: home,
		Temp: temp,
	}, named
}

// named is the owner of the host the desktop named.
func (c *Capability) named() (clientport.Tunnel, error) {
	host, known := c.hosted()
	if !known {
		return nil, failure.New(failure.Refused, tunnel.CodeUnusable)
	}
	result := c.Use(host)
	if result.Code != "" {
		return nil, failure.New(failure.Refused, result.Code)
	}
	return result.Tunnel, nil
}

// unowned asks about the client's folder before the first start.
func (c *Capability) unowned() error {
	host, _ := c.hosted()
	return c.deps.UnownedAt(host.Root)
}

// sampled reads one probe of the runtime the caller supervises. The probe asked
// whatever runs now: another generation than the one sampled is never ready for
// it.
func sampled(state tunnel.Snapshot, runtime string, ready bool) (bool, connector.Verdict) {
	if running := state.RuntimeGeneration; running != "" && running != runtime {
		ready = false
	}
	return ready, connector.TransportVerdict(seen(state), runtime, ready)
}

func seen(state tunnel.Snapshot) *connector.TunnelObservation {
	return connector.ObserveTunnel(state.RuntimeGeneration, state.Exit != nil, state.Exit != nil && state.Exit.Exited)
}
