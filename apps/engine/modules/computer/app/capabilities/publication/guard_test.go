package publication

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

var (
	guardHost = connector.Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: 1,
	}
	guardPublication = identity.Publication{
		Fence:            "1",
		SettingsRevision: "2",
	}
)

// guarded is a root with the publication the guard is bound to, at revision 1.
func guarded(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.svc.activation.Revision, h.svc.known = 1, &publication.Known{Publication: guardPublication}
	return h
}

func heldEventually(t *testing.T, what string, held func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !held() {
		if time.Now().After(deadline) {
			t.Fatal(what, "was never held")
		}
		time.Sleep(time.Millisecond)
	}
}

// The guard joins its own gate to the root in one fixed order: guard, fence,
// root state. With the state gate held elsewhere it waits holding the other
// two; with the fence held elsewhere it waits holding only the guard. Its
// callback runs with all three held.
func TestGuardJoinsTheRootGatesInOrder(t *testing.T) {
	h := guarded(t)
	ctx := context.Background()
	var own sync.Mutex
	g := NewGuard(h.svc, &own, ctx, guardHost, guardPublication, 1)
	join := func() (<-chan [3]bool, <-chan error) {
		inside, done := make(chan [3]bool, 1), make(chan error, 1)
		go func() {
			done <- g.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
				Host: guardHost,
				Inspect: func(current bool) error {
					inside <- [3]bool{mutexHeld(&own), mutexHeld(&h.fence), mutexHeld(&h.state)}
					if !current {
						return errors.New("not current")
					}
					return nil
				},
			})
		}()
		return inside, done
	}
	h.state.Lock()
	inside, done := join()
	heldEventually(t, "the guard and the fence before the root state", func() bool { return mutexHeld(&own) && mutexHeld(&h.fence) })
	h.state.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := <-inside; got != [3]bool{true, true, true} {
		t.Fatal("callback outside the joined gates", got)
	}
	h.fence.Lock()
	inside, done = join()
	heldEventually(t, "the guard before the fence", func() bool { return mutexHeld(&own) })
	if mutexHeld(&h.state) {
		t.Fatal("the root state was taken before the fence")
	}
	h.fence.Unlock()
	if err := <-done; err != nil || <-inside != [3]bool{true, true, true} {
		t.Fatal(err)
	}
}

// Current is an open guard, live call and lifetime contexts, the exact host, a
// known root, an unexhausted fence at the guard's revision and the exact
// publication. The fence's active bit is not part of it.
func TestGuardCurrentness(t *testing.T) {
	type change func(g *Guard, h *harness, host *connector.Host, end, endLifetime context.CancelFunc) bool
	cases := map[string]change{
		"current": func(*Guard, *harness, *connector.Host, context.CancelFunc, context.CancelFunc) bool { return true },
		"active fence": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.activation.Active = true
			return true
		},
		"closed": func(g *Guard, _ *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			g.Close()
			g.Close()
			return false
		},
		"ended call": func(_ *Guard, _ *harness, _ *connector.Host, end, _ context.CancelFunc) bool {
			end()
			return false
		},
		"ended lifetime": func(_ *Guard, _ *harness, _ *connector.Host, _, endLifetime context.CancelFunc) bool {
			endLifetime()
			return false
		},
		"other host": func(_ *Guard, _ *harness, host *connector.Host, _, _ context.CancelFunc) bool {
			host.RuntimeID = "other"
			return false
		},
		"unknown root": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.unknown = true
			return false
		},
		"exhausted fence": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.activation.Exhausted = true
			return false
		},
		"moved fence": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.activation.Revision = 2
			return false
		},
		"no publication": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.known = nil
			return false
		},
		"other publication": func(_ *Guard, h *harness, _ *connector.Host, _, _ context.CancelFunc) bool {
			h.svc.known.Publication.SettingsRevision = "9"
			return false
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			h := guarded(t)
			ctx, end := context.WithCancel(context.Background())
			defer end()
			lifetime, endLifetime := context.WithCancel(context.Background())
			defer endLifetime()
			host := guardHost
			g := NewGuard(h.svc, &sync.Mutex{}, lifetime, guardHost, guardPublication, 1)
			want := change(g, h, &host, end, endLifetime)
			var got *bool
			if err := g.WithConnectorCurrent(ctx, capabilityport.WithConnectorCurrentParams{
				Host:    host,
				Inspect: func(current bool) error { got = &current; return nil },
			}); err != nil || got == nil || *got != want {
				t.Fatal("currentness", got, want, err)
			}
		})
	}
}

// A nil context or callback is the root's refusal and takes nothing; the
// inspection's own error is returned unchanged.
func TestGuardRefusesAndPassesTheInspectionError(t *testing.T) {
	h := guarded(t)
	g := NewGuard(h.svc, &sync.Mutex{}, context.Background(), guardHost, guardPublication, 1)
	var none context.Context
	if err := g.WithConnectorCurrent(none, capabilityport.WithConnectorCurrentParams{
		Host:    guardHost,
		Inspect: func(bool) error { return nil },
	}); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("nil context", err)
	}
	if err := g.WithConnectorCurrent(context.Background(), capabilityport.WithConnectorCurrentParams{
		Host:    guardHost,
		Inspect: nil,
	}); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("nil callback", err)
	}
	refused := errors.New("refused")
	if err := g.WithConnectorCurrent(context.Background(), capabilityport.WithConnectorCurrentParams{
		Host:    guardHost,
		Inspect: func(bool) error { return refused },
	}); err != refused {
		t.Fatal(err)
	}
}

// A guard joins exactly the root it was built over.
func TestGuardJoinsOnlyItsOwnRoot(t *testing.T) {
	h, other := guarded(t), guarded(t)
	g := NewGuard(h.svc, &sync.Mutex{}, context.Background(), guardHost, guardPublication, 1)
	if !g.Joins(h.svc) || g.Joins(other.svc) || g.Joins(nil) {
		t.Fatal("root identity")
	}
}
