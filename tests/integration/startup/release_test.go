//go:build unix

package startup_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/role"
)

// endingTunnel is a tunnel owner that confirms any file and closes with the given
// outcome.
type endingTunnel struct {
	computerclient.Tunnel
	outcome error
}

func (e endingTunnel) Shutdown() error { return e.outcome }

func (endingTunnel) Verify(context.Context, tunnel.Executable) error { return nil }

// The next core takes the profile's store and then settles what this run left
// unknown, so a close that cannot confirm the client's end keeps the store for
// the end of the process.
func TestReleaseKeepsTheStoreOverAClientNotKnownToHaveEnded(t *testing.T) {
	unconfirmed := errors.New("CONNECTOR_STOP_UNCONFIRMED")
	for name, ended := range map[string]error{"ended": nil, "not known to have ended": unconfirmed} {
		t.Run(name, func(t *testing.T) {
			launch := role.First(t)
			runtime, err := container.NewNativeRuntime(context.Background(), launch, role.Generation, boot.BuildID)
			if err != nil {
				t.Fatal(err)
			}
			service := tunnelsvc.New(func(tunnelsvc.Host, func(tunnel.Report)) (computerclient.Tunnel, error) {
				return endingTunnel{outcome: ended}, nil
			}, clock.System{})
			// The first call of a start builds the owner.
			start := tunnelsvc.Client{Service: func() *tunnelsvc.Service { return service },
				Host: func() (tunnelsvc.Host, bool) {
					return tunnelsvc.Host{Root: "/root", Home: "/home", Temp: "/temp"}, true
				}}
			if err := start.Verify(context.Background(), tunnel.Executable{}); err != nil {
				t.Fatal(errors.Join(err, runtime.Close()))
			}
			runtime.Connect(service)
			if err := runtime.Close(); !errors.Is(err, ended) {
				t.Fatal(err)
			}
			next, err := accessrepo.OpenMode(context.Background(), "open", filepath.Join(launch.Profile.Root, "computer"),
				accessrepo.Binding{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID}, accessrepo.Clock{})
			if err == nil {
				defer func() { _ = next.Close() }()
			}
			if held := err != nil; held != (ended != nil) {
				t.Fatal("the store is held:", held, err)
			}
		})
	}
}
