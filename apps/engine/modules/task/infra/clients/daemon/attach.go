//go:build darwin || linux

package daemon

import (
	"context"
	"os"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	"github.com/legrch/farol/pkg/fields"
)

// Attach starts the proxy of exactly that executable at exactly that socket. The
// proxy forwards bytes; it starts no Codex and owns none.
func (c *Connections) Attach(ctx context.Context, host clientport.CodexHost) (clientport.CodexConnection, error) {
	if !filesystemclient.Canonical(host.Home) {
		return nil, failure(codex.RouteUnavailable)
	}
	stamp, err := executable(ctx, host)
	if err != nil {
		return nil, failure(codex.RouteUnavailable)
	}
	socket, err := c.socket(host.Socket)
	if err != nil {
		return nil, err
	}
	if host.Server != (codex.ServerIdentity{}) && boundaryclient.Server(socket) != host.Server {
		return nil, failure(codex.DaemonIdentityMismatch)
	}
	folder, err := c.folder()
	if err != nil {
		return nil, failure(codex.RouteUnavailable)
	}
	attached := &connection{
		owner:  c,
		host:   host,
		socket: socket,
		stamp:  stamp,
		folder: folder,
		next:   1,
		ended:  make(chan struct{}),
	}
	if err := attached.start(); err != nil {
		_ = os.RemoveAll(folder)
		return nil, failure(codex.ProxyLaunchFailed)
	}
	if err := attached.initialize(ctx); err != nil {
		if attached.Close() != nil {
			return nil, failure(codex.RouteUnavailable)
		}
		return nil, err
	}
	return attached, nil
}

// folder is private and new. Its name is one that the probe sweeps from the same
// scratch root, should this engine be killed before it removes it.
func (c *Connections) folder() (string, error) {
	if err := private(c.scratch); err != nil {
		return "", err
	}
	return os.MkdirTemp(c.scratch, "probe-route-")
}

func (c *connection) initialize(ctx context.Context) error {
	return c.within(ctx, func() error {
		if err := c.ws.Handshake("/rpc", "codex-app-server"); err != nil {
			return err
		}
		said, err := c.ask("initialize", map[string]any{"clientInfo": map[string]any{
			"name":    "farol-shared-handoff",
			"version": "1",
		},
			"capabilities": map[string]any{"experimentalApi": true}})
		if err != nil {
			return err
		}
		if _, named := fields.Text(said, "userAgent"); !named || !fields.Equals(said, "codexHome", c.host.Home) || !fields.Equals(said, "platformFamily", "unix") || !fields.Equals(said, "platformOs", "macos") {
			return failure(codex.ProxyInvalidIdentity)
		}
		return c.tell(map[string]any{
			"method": "initialized",
			"params": map[string]any{},
		})
	})
}
