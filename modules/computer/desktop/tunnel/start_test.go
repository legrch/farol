package tunnel

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/client"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	infra "github.com/legrch/farol/modules/computer/infra/tunnel"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// The real owner, with no client running: nothing is ever spawned.
func TestAStartReachesTheOneOwnerOfItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	at := Host{Root: private, Home: private, Temp: private}
	adapter := New(func(host Host, report func(client.TunnelReport)) (client.Tunnel, error) {
		return infra.New(infra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp,
			Anchor: []string{"/no/anchor"}, Report: report})
	})
	t.Cleanup(func() { _ = adapter.Close() })
	// Before an owner is built the desktop's sample is of a runtime that does not
	// answer, and so is a start's.
	if got, sampled := adapter.Sample(ctx, "generation"); !sampled || got != connector.TransportUnreachable {
		t.Fatal(got, sampled)
	}
	owner, err := adapter.Owner(at)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := adapter.Owner(at); err != nil || again != owner {
		t.Fatal("a second owner", err)
	}
	refused := func(name string, err error, got client.Tunnel) {
		t.Helper()
		var classified *failure.Error
		if got != nil || !errors.As(err, &classified) || classified.Kind() != failure.Refused {
			t.Fatal(name, got, err)
		}
	}
	other, err := adapter.Owner(Host{Root: "/elsewhere", Home: private, Temp: private})
	refused("another host", err, other)
	if got, sampled := adapter.Sample(ctx, "generation"); !sampled || got != connector.TransportUnreachable || owner.State().Running {
		t.Fatal(got, sampled)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if got, sampled := adapter.Sample(ended, "generation"); sampled {
		t.Fatal("a sample for a caller that stopped waiting", got)
	}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	late, err := adapter.Owner(at)
	refused("after the close", err, late)
}

func TestASampleIsJudgedByTheRuntimeItNames(t *testing.T) {
	code := 1
	for name, test := range map[string]struct {
		state client.TunnelState
		ready bool
		want  connector.Verdict
	}{
		"healthy":                        {client.TunnelState{Running: true, RuntimeGeneration: "mine"}, true, connector.TransportHealthy},
		"not answering":                  {client.TunnelState{Running: true, RuntimeGeneration: "mine"}, false, connector.TransportUnreachable},
		"another runtime":                {client.TunnelState{Running: true, RuntimeGeneration: "other"}, true, connector.TransportUnknown},
		"a known exit":                   {client.TunnelState{RuntimeGeneration: "mine", Exit: &client.TunnelExit{Exited: true, Code: &code}}, false, connector.TransportExited},
		"an exit of unknown end":         {client.TunnelState{Running: true, RuntimeGeneration: "mine", Exit: &client.TunnelExit{}}, false, connector.TransportUnknown},
		"no runtime is not unknown":      {client.TunnelState{}, false, connector.TransportUnreachable},
		"another runtime, not answering": {client.TunnelState{Running: true, RuntimeGeneration: "other"}, false, connector.TransportUnknown},
	} {
		s := serve(t)
		s.owner.state, s.owner.ready = test.state, test.ready
		if _, err := s.adapter.Owner(Host{Root: host.Root, Home: host.Home, Temp: host.Temp}); err != nil {
			t.Fatal(err)
		}
		if got, sampled := s.adapter.Sample(context.Background(), "mine"); !sampled || got != test.want {
			t.Fatal(name, got, sampled)
		}
	}
}

// The answer of a probe that its caller's end cut short is no evidence.
func TestAProbeCutShortIsNoSample(t *testing.T) {
	s := serve(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cut := &cutting{owner: s.owner, cancel: cancel}
	s.adapter.owner = cut
	if got, sampled := s.adapter.Sample(ctx, "mine"); sampled {
		t.Fatal(got)
	}
}

// cutting is an owner whose caller ends while it is probed.
type cutting struct {
	*owner
	cancel context.CancelFunc
}

func (c *cutting) Ready(context.Context) bool {
	c.cancel()
	return false
}

func TestTheClientOfAStartWaitsForItsAdapterAndItsHost(t *testing.T) {
	ctx := context.Background()
	private := t.TempDir()
	var adapter *Adapter
	built, known := 0, false
	late := Client{Adapter: func() *Adapter { return adapter }, Host: func() (Host, bool) { return Host{Root: private, Home: private, Temp: private}, known }}
	unusable := func(when string) {
		t.Helper()
		_, probed := late.Probe(ctx, client.TunnelSelection{})
		_, started := late.Start(ctx, client.TunnelStart{})
		for _, err := range []error{probed, started, late.Verify(ctx, client.TunnelExecutable{}),
			late.Configure(ctx, client.TunnelConfiguration{}), late.Doctor(ctx, client.TunnelDoctor{})} {
			var classified *failure.Error
			if !errors.As(err, &classified) || classified.Kind() != failure.Refused {
				t.Fatal(when, err)
			}
		}
		// Without an owner nothing runs, so there is nothing to end.
		late.Closing(true)
		if err := late.Stop(); err != nil || late.State() != (client.TunnelState{}) || built != 0 {
			t.Fatal(when, err, built)
		}
	}
	unusable("no adapter")
	if _, sampled := late.Sample(ctx, "generation"); sampled {
		t.Fatal("a sample of no adapter")
	}
	adapter = New(func(host Host, report func(client.TunnelReport)) (client.Tunnel, error) {
		built++
		return infra.New(infra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp, Anchor: []string{"/no/anchor"}, Report: report})
	})
	t.Cleanup(func() { _ = adapter.Close() })
	unusable("no host")
	known = true
	if err := late.Verify(ctx, client.TunnelExecutable{Path: "/none", SHA256: "digest"}); err == nil || built != 1 {
		t.Fatal(err, built)
	}
	// A stop here counts beside the desktop's own.
	before := adapter.stops
	if err := late.Stop(); err != nil || adapter.stops == before || late.State().Running {
		t.Fatal(err, before, adapter.stops)
	}
}

// Before any call built an owner a client may still have been left, so a Stop
// asks about it and builds nothing.
func TestAStopWithoutAnOwnerAsksAboutAClientThatWasLeft(t *testing.T) {
	left := errors.New("held")
	adapter := New(func(Host, func(client.TunnelReport)) (client.Tunnel, error) {
		t.Error("an owner was built")
		return nil, errors.New("built")
	})
	t.Cleanup(func() { _ = adapter.Close() })
	stopping := Client{Adapter: func() *Adapter { return adapter }, Host: func() (Host, bool) { return Host{}, false },
		Unowned: func() error { return left }}
	if err := stopping.Stop(); !errors.Is(err, left) {
		t.Fatal(err)
	}
	// So does the question of a key change, and a free lock is its proof.
	if err := stopping.Left(context.Background()); !errors.Is(err, left) {
		t.Fatal(err)
	}
	left = nil
	if err := stopping.Left(context.Background()); err != nil {
		t.Fatal(err)
	}
	stopping.Unowned = nil
	if stopping.Left(context.Background()) == nil {
		t.Fatal("nobody asked and no client is proven gone")
	}
}
