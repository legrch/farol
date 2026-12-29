package tunnel

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	infra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	"github.com/legrch/farol/pkg/clock"
)

func TestTheClientOfAStartWaitsForItsAdapterAndItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	var service *Service
	built, known := 0, false
	late := Client{Service: func() *Service { return service }, Host: func() (Host, bool) { return Host{Root: private, Home: private, Temp: private}, known }}
	unusable := func(when string) {
		t.Helper()
		_, probed := late.Probe(ctx, tunnel.Selection{})
		_, started := late.Start(ctx, client.TunnelStart{})
		for _, err := range []error{probed, started, late.Verify(ctx, tunnel.Executable{}),
			late.Configure(ctx, client.TunnelConfiguration{}), late.Doctor(ctx, client.TunnelDoctor{})} {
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
	unusable("no service")
	if _, sampled := late.Sample(ctx, "generation"); sampled {
		t.Fatal("a sample of no service")
	}
	service = New(func(host Host, report func(tunnel.Report)) (client.Tunnel, error) {
		built++
		return infra.New(infra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp, Anchor: []string{"/no/anchor"}, Report: report})
	}, clock.System{})
	t.Cleanup(func() { _, _ = service.Close(context.Background(), CloseCommand{}) })
	unusable("no host")
	known = true
	if err := late.Verify(ctx, tunnel.Executable{Path: "/none", SHA256: "digest"}); err == nil || built != 1 {
		t.Fatal(err, built)
	}
	// A stop here counts beside the desktop's own.
	before := service.stops
	if err := late.Stop(); err != nil || service.stops == before || late.State().Running {
		t.Fatal(err, before, service.stops)
	}
}

// Before any call built an owner a client may still have been left, so a Stop
// asks about it and builds nothing.
func TestAStopWithoutAnOwnerAsksAboutAClientThatWasLeft(t *testing.T) {
	left := errors.New("held")
	service := New(func(Host, func(tunnel.Report)) (client.Tunnel, error) {
		t.Error("an owner was built")
		return nil, errors.New("built")
	}, clock.System{})
	t.Cleanup(func() { _, _ = service.Close(context.Background(), CloseCommand{}) })
	stopping := Client{Service: func() *Service { return service }, Host: func() (Host, bool) { return Host{}, false },
		Unowned: func() error { return left }}
	if err := stopping.Stop(); !errors.Is(err, left) {
		t.Fatal(err)
	}
	if err := stopping.Left(t.Context()); !errors.Is(err, left) {
		t.Fatal(err)
	}
	// Nobody holds the client's lock: a first key is not refused for a host
	// that the desktop has not named yet.
	left = nil
	if err := stopping.Left(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestNobodyJudgesUntilOneIsNamed(t *testing.T) {
	s := serve(t)
	s.judgedBy(nil)
	if got := s.probe(ProbeCommand{Host: host}); got.Refused != "SETTINGS_UNAVAILABLE" {
		t.Fatal(got)
	}
	if got := s.check("run"); got.Refused != "SETTINGS_UNAVAILABLE" || got.Evidence || len(s.owner.said()) != 0 {
		t.Fatal(got, s.owner.said())
	}
}
