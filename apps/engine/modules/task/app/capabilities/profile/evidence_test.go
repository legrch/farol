package profile

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type evidenceClient struct {
	*fixtureClient
	read func(task.Binding, task.Reference) (task.TurnEvidence, error)
}

func (c *evidenceClient) Evidence(_ context.Context, input clientport.EvidenceParams) (task.TurnEvidence, error) {
	b, at := input.Binding, input.At

	return c.read(b, at)
}

func TestEvidenceIsReadOverAClientOfItsOwnAndClosed(t *testing.T) {
	f := newHandoffFixture(t)
	at := task.Reference{
		ThreadID: "thread",
		TurnID:   "provider-turn",
	}
	want := task.TurnEvidence{
		Reference:    at,
		CommandCount: 1,
	}
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{
			fixtureClient: c.(*fixtureClient),
			read: func(b task.Binding, got task.Reference) (task.TurnEvidence, error) {
				if b != fixtureBinding() || got != at || len(f.profile.clients) != 1 {
					t.Error("not the asked turn, or a read Close does not know of", b, got, len(f.profile.clients))
				}
				if err := f.dispatch(context.Background(), task.Intent{}); !errors.Is(err, domain.ErrUnsupported) {
					t.Error("a reading client may send", err)
				}
				return want, nil
			},
		}, nil
	}
	for opened := 1; opened <= 2; opened++ {
		got, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
			Scope: f.scope("task"),
			At:    at,
		})
		if err != nil || !reflect.DeepEqual(got, want) || len(f.opened) != opened || f.opened[opened-1].closes != 1 || len(f.profile.clients) != 0 {
			t.Fatal(got, err, len(f.opened), len(f.profile.clients))
		}
	}
}

func TestEvidenceRefusesAnotherScopeAndAClosedLifetime(t *testing.T) {
	at := task.Reference{
		ThreadID: "thread",
		TurnID:   "provider-turn",
	}
	f := newHandoffFixture(t)
	other := f.scope("task")
	other.Turn.OwnerID = "another"
	if _, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: other,
		At:    at,
	}); !errors.Is(err, domain.ErrIdentity) || len(f.opened) != 0 {
		t.Fatal("another owner's turn", err, len(f.opened))
	}
	f.closed.Store(true)
	if _, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: f.scope("task"),
		At:    at,
	}); !errors.Is(err, domain.ErrUnavailable) || len(f.opened) != 0 {
		t.Fatal("a closed lifetime", err, len(f.opened))
	}
}

// Evidence has one place, beside the turnstile: a second read is given up at once
// and opens nothing.
func TestOneEvidenceReadAtATime(t *testing.T) {
	at := task.Reference{
		ThreadID: "thread",
		TurnID:   "provider-turn",
	}
	f := newHandoffFixture(t)
	reading, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{
			fixtureClient: c.(*fixtureClient),
			read: func(task.Binding, task.Reference) (task.TurnEvidence, error) {
				if reads.Add(1) == 1 {
					close(reading)
					<-release
				}
				return task.TurnEvidence{}, nil
			},
		}, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
			Scope: f.scope("task"),
			At:    at,
		})
		done <- err
	}()
	<-reading
	_, second := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: f.scope("task"),
		At:    at,
	})
	free := f.profile.TryHold(context.Background())
	close(release)
	if first := <-done; first != nil || !errors.Is(second, domain.ErrUnavailable) || free == nil || reads.Load() != 1 {
		t.Fatal(first, second, free == nil, reads.Load())
	}
	free()
	if _, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: f.scope("task"),
		At:    at,
	}); err != nil || len(f.opened) != 2 {
		t.Fatal("the place was not given back", err, len(f.opened))
	}
}

// A client that does not close keeps the place, so such clients do not pile up.
func TestAnEvidenceClientThatDoesNotCloseIsTheLast(t *testing.T) {
	at := task.Reference{
		ThreadID: "thread",
		TurnID:   "provider-turn",
	}
	f := newHandoffFixture(t)
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) {
		opened := c.(*fixtureClient)
		opened.err = domain.ErrUnknown
		return &evidenceClient{
			fixtureClient: opened,
			read: func(task.Binding, task.Reference) (task.TurnEvidence, error) {
				return task.TurnEvidence{CommandCount: 1}, nil
			},
		}, nil
	}
	if got, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: f.scope("task"),
		At:    at,
	}); err != nil || got.CommandCount != 1 {
		t.Fatal("what was read is no less read", got, err)
	}
	if _, err := f.profile.Evidence(context.Background(), capabilityport.EvidenceParams{
		Scope: f.scope("task"),
		At:    at,
	}); !errors.Is(err, domain.ErrUnavailable) || len(f.opened) != 1 || len(f.profile.clients) != 1 {
		t.Fatal("another client beside one that did not close", err, len(f.opened), len(f.profile.clients))
	}
	if err := f.profile.Close(context.Background()); !errors.Is(err, domain.ErrUnknown) || f.opened[0].closes != 1 {
		t.Fatal("unknown cleanup was lost or repeated", err, f.opened[0].closes)
	}
}
