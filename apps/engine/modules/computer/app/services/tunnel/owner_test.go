package tunnel

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	infra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	"github.com/legrch/farol/pkg/clock"
)

func ownerOf(s *Service, host Host) (client.Tunnel, error) {
	got, err := s.Owner(context.Background(), OwnerCommand{Host: host})
	if err != nil {
		return nil, err
	}
	return got.Tunnel, nil
}

// The real owner, with no client running: nothing is ever spawned.
func TestAStartReachesTheOneOwnerOfItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	at := Host{Root: private, Home: private, Temp: private}
	service := New(func(host Host, report func(tunnel.Report)) (client.Tunnel, error) {
		return infra.New(infra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp,
			Anchor: []string{"/no/anchor"}, Report: report})
	}, clock.System{})
	t.Cleanup(func() { _, _ = service.Close(ctx, CloseCommand{}) })
	// Before an owner is built the desktop's sample is of a runtime that does not
	// answer, and so is a start's.
	if got, sampled := sampleOf(ctx, t, service, "generation"); !sampled || got != connector.TransportUnreachable {
		t.Fatal(got, sampled)
	}
	owner, err := ownerOf(service, at)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := ownerOf(service, at); err != nil || again != owner {
		t.Fatal("a second owner", err)
	}
	refused := func(name string, err error, got client.Tunnel) {
		t.Helper()
		var classified *failure.Error
		if got != nil || !errors.As(err, &classified) || classified.Kind() != failure.Refused {
			t.Fatal(name, got, err)
		}
	}
	other, err := ownerOf(service, Host{Root: "/elsewhere", Home: private, Temp: private})
	refused("another host", err, other)
	if got, sampled := sampleOf(ctx, t, service, "generation"); !sampled || got != connector.TransportUnreachable || owner.State().Running {
		t.Fatal(got, sampled)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if got, sampled := sampleOf(ended, t, service, "generation"); sampled {
		t.Fatal("a sample for a caller that stopped waiting", got)
	}
	if _, err := service.Close(ctx, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	late, err := ownerOf(service, at)
	refused("after the close", err, late)
}

func TestOneHostForABackend(t *testing.T) {
	s := serve(t)
	s.owned()
	other := host
	other.Root = "/other"
	if got := s.probe(ProbeCommand{Host: other}); got.Refused != unusable || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
}
