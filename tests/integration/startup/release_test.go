//go:build unix

package startup_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/role"
)

// endingTunnel is a tunnel owner that confirms any file and closes with the given
// outcome.
type endingTunnel struct {
	clientport.Tunnel
	outcome error
}

func (e endingTunnel) Shutdown() error { return e.outcome }

func (endingTunnel) Verify(context.Context, tunnel.Executable) error { return nil }

// The next core takes the profile's store and then settles what this run left
// unknown, so a close that cannot confirm the client's end keeps the store for
// the end of the process.
func TestReleaseKeepsTheStoreOverAClientNotKnownToHaveEnded(t *testing.T) {
	unconfirmed := errors.New("CONNECTOR_STOP_UNCONFIRMED")
	for name, ended := range map[string]error{
		"ended":                   nil,
		"not known to have ended": unconfirmed,
	} {
		t.Run(name, func(t *testing.T) {
			launch := role.First(t)
			c := tunnelcap.New(tunnelcap.Deps{Factory: tunnelBuild(func(tunnel.Host, func(tunnel.Report)) (clientport.Tunnel, error) {
				return endingTunnel{outcome: ended}, nil
			})})
			service := tunnelsvc.New(tunnelsvc.Deps{
				Tunnel: c,
				Timers: clock.System{},
			})
			runtime, err := container.NewNativeRuntime(context.Background(), launch, role.Generation, boot.BuildID, c, service)
			if err != nil {
				t.Fatal(err)
			}
			// The first call of a start builds the owner.
			used := c.Use(tunnel.Host{
				Root: "/root",
				Home: "/home",
				Temp: "/temp",
			})
			if used.Code != "" {
				t.Fatal(used.Code, runtime.Close())
			}
			if err := used.Tunnel.Verify(context.Background(), tunnel.Executable{}); err != nil {
				t.Fatal(errors.Join(err, runtime.Close()))
			}
			if err := runtime.Close(); !errors.Is(err, ended) {
				t.Fatal(err)
			}
			next, err := accessrepo.OpenMode(context.Background(), "open", filepath.Join(launch.Profile.Root, "computer"),
				accessrepo.Binding{
					ProfileID:  launch.Profile.ProfileID,
					OwnerID:    launch.OwnerID,
					ComputerID: launch.ComputerID,
				}, accessrepo.Clock{})
			if err == nil {
				defer func() { _ = next.Close() }()
			}
			if held := err != nil; held != (ended != nil) {
				t.Fatal("the store is held:", held, err)
			}
		})
	}
}

type tunnelBuild func(tunnel.Host, func(tunnel.Report)) (clientport.Tunnel, error)

func (f tunnelBuild) Build(p clientport.BuildParams) (clientport.Tunnel, error) {
	return f(p.Host, p.Observer.Report)
}
func (tunnelBuild) Held(string) bool     { return false }
func (tunnelBuild) Unowned(string) error { return nil }
