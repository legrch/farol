package delivery

import (
	"context"
	"errors"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func TestInstallationSpendsOnlyTheLocalRoute(t *testing.T) {
	for _, route := range []string{"unknown", "live", "unrouted", "offline", "oversize", "missing owner", "canceled"} {
		t.Run(route, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			session := updater.RequestClosedUpdate()
			cmd := ApplyCommand{Session: session, Source: before, Path: "/archive", Manifest: []byte(readyManifest)}
			switch route {
			case "unknown":
				session.Route(updater.EngineUnknown)
			case "live":
				session.Route(updater.EngineRunning)
			case "unrouted":
			default:
				session.Route(updater.EngineAbsent)
			}
			if route == "oversize" {
				cmd.Manifest = make([]byte, 16385)
			}
			if route == "canceled" {
				cancel()
			}
			copy := *session
			calls := 0
			var late func(context.Context, LocalUpdate) error
			installation := Installation{WithOwner: func(_ context.Context, b release.Build, path string, raw []byte, run func(context.Context, LocalUpdate) error) error {
				calls++
				if b != before || path != "/archive" || string(raw) != readyManifest || copy.BeginInspection() {
					t.Fatal("capture changed or route still open")
				}
				raw[0] = 0
				late = run
				return nil
			}}
			if route == "missing owner" {
				installation.WithOwner = nil
			}
			got, err := installation.Run(ctx, cmd)
			if err == nil || got != nil {
				t.Fatal(got, err)
			}
			if route == "offline" {
				var failure *delivery.Failure
				if calls != 1 || !errors.As(err, &failure) || !failure.Unknown || late == nil || late(ctx, LocalUpdate{}) == nil || string(cmd.Manifest) != readyManifest {
					t.Fatal("unobserved or retained invocation", calls, err)
				}
			} else if calls != 0 {
				t.Fatal("opened without authority")
			}
			cmd.Session = &copy
			if again, err := installation.Run(t.Context(), cmd); again != nil || err == nil || calls > 1 {
				t.Fatal("invocation replayed")
			}
		})
	}
}
