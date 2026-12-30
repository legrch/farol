package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Current reads the tunnel that has been joined at the time of the request.
type Current func() *Service

// TunnelState is what the tunnel's owner holds when it is asked, zero where no
// tunnel was joined.
func (current Current) TunnelState() tunnel.State {
	held, _ := current().State(context.Background(), StateQuery{})
	return held.State
}

// Running reports a tunnel client under way, false where no tunnel was joined.
func (current Current) Running() bool {
	client, _ := current().Running(context.Background(), RunningQuery{})
	return client.Running
}

// Environment reads the latest desktop directories for the client under Root.
type Environment struct {
	Directory   string
	Directories func() (string, string, bool)
	Held        func(string) bool
	UnownedAt   func(string) error
}

// Host is what the tunnel client runs in, false until the desktop named it.
func (a Environment) Host() (Host, bool) {
	home, temp, named := a.Directories()
	return Host{Root: a.Directory, Home: home, Temp: temp}, named
}

// Root keeps the directory known flag for Start.
func (a Environment) Root() (string, bool) {
	host, known := a.Host()
	return host.Root, known
}

// Earlier checks the client folder even before the desktop names its host.
func (a Environment) Earlier() bool { host, _ := a.Host(); return a.Held(host.Root) }

// Unowned asks about the same folder before the first start.
func (a Environment) Unowned() error { host, _ := a.Host(); return a.UnownedAt(host.Root) }
