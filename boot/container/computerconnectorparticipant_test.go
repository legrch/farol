package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	tunneldesktop "github.com/legrch/farol/modules/computer/desktop/tunnel"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
)

// endingTunnel is a tunnel owner that only closes, with the given outcome.
type endingTunnel struct {
	computerclient.Tunnel
	outcome error
}

func (e endingTunnel) Shutdown() error { return e.outcome }

// The next core takes the profile's store and then settles what this run left
// unknown, so a close that cannot confirm the client's end keeps the store for
// the end of the process.
func TestReleaseKeepsTheStoreOverAClientNotKnownToHaveEnded(t *testing.T) {
	unconfirmed := errors.New("CONNECTOR_STOP_UNCONFIRMED")
	for name, ended := range map[string]error{"ended": nil, "not known to have ended": unconfirmed} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			binding := accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
			store, err := accessrepo.OpenMode(context.Background(), "create", root, binding, accessrepo.Clock{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			tunnel := tunneldesktop.New(func(tunneldesktop.Host, func(computerclient.TunnelReport)) (computerclient.Tunnel, error) {
				return endingTunnel{outcome: ended}, nil
			})
			if _, err := tunnel.Owner(tunneldesktop.Host{Root: "/root", Home: "/home", Temp: "/temp"}); err != nil {
				t.Fatal(err)
			}
			runtime := &nativeRuntime{owners: owners{store: store, tunnel: tunnel}}
			if err := runtime.Close(); !errors.Is(err, ended) {
				t.Fatal(err)
			}
			next, err := accessrepo.Open(root, binding, accessrepo.Clock{})
			if err == nil {
				defer func() { _ = next.Close() }()
			}
			if held := err != nil; held != (ended != nil) {
				t.Fatal("the store is held:", held, err)
			}
		})
	}
}
