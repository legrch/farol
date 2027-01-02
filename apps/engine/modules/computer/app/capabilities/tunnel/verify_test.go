package tunnel

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
)

func TestTheClientOfAStartWaitsForItsAdapterAndItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	built, known := 0, false
	late := New(Deps{Factory: tunnelBuild(func(host tunnel.Host, report func(tunnel.Report)) (clientport.Tunnel, error) {
		built++
		return tunnelclient.New(tunnelclient.Config{
			Root:   host.Root,
			Home:   host.Home,
			Temp:   host.Temp,
			Anchor: []string{"/no/anchor"},
			Report: report,
		})
	})})
	late.Place(private, named{
		home:  private,
		temp:  private,
		known: &known,
	})
	t.Cleanup(func() { _ = late.Shutdown(func() {}) })
	unusable := func(when string) {
		t.Helper()
		_, probed := late.Probe(ctx, tunnel.Selection{})
		_, started := late.Start(ctx, clientport.TunnelStart{})
		for _, err := range []error{probed, started, late.Verify(ctx, tunnel.Executable{}),
			late.Configure(ctx, clientport.TunnelConfiguration{}), late.Doctor(ctx, clientport.TunnelDoctor{})} {
			var classified *failure.Error
			if !errors.As(err, &classified) || classified.Kind() != failure.Refused {
				t.Fatal(when, err)
			}
		}
		// Without an owner nothing runs, so there is nothing to end.
		late.Closing(true)
		if err := late.Stop(); err != nil || late.State() != (tunnel.State{}) || built != 0 {
			t.Fatal(when, err, built)
		}
	}
	unusable("no host")
	known = true
	if err := late.Verify(ctx, tunnel.Executable{
		Path:   "/none",
		SHA256: "digest",
	}); err == nil || built != 1 {
		t.Fatal(err, built)
	}
	// A stop here counts beside the desktop's own.
	before := late.stops
	if err := late.Stop(); err != nil || late.stops == before || late.State().Running {
		t.Fatal(err, before, late.stops)
	}
}
