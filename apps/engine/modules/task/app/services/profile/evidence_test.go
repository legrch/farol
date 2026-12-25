package profile

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type evidenceClient struct {
	*fixtureClient
	read func(task.Binding, task.Reference) (clientport.TurnEvidence, error)
}

func (c *evidenceClient) Evidence(_ context.Context, b task.Binding, at task.Reference) (clientport.TurnEvidence, error) {
	return c.read(b, at)
}

func TestEvidenceIsReadOverAClientOfItsOwnAndClosed(t *testing.T) {
	f := newHandoffFixture(t)
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	want := clientport.TurnEvidence{Reference: at, CommandCount: 1}
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{fixtureClient: client.(*fixtureClient), read: func(b task.Binding, got task.Reference) (clientport.TurnEvidence, error) {
			if b != fixtureBinding() || got != at || len(f.service.clients) != 1 {
				t.Error("not the asked turn, or a read Close does not know of", b, got, len(f.service.clients))
			}
			if err := f.dispatch(context.Background(), task.Intent{}); !errors.Is(err, task.ErrUnsupported) {
				t.Error("a reading client may send", err)
			}
			return want, nil
		}}, nil
	}
	for opened := 1; opened <= 2; opened++ {
		got, err := f.handoff.Evidence(context.Background(), f.scope("task"), at)
		if err != nil || !reflect.DeepEqual(got, want) || len(f.opened) != opened || f.opened[opened-1].closes != 1 || len(f.service.clients) != 0 {
			t.Fatal(got, err, len(f.opened), len(f.service.clients))
		}
	}
}

func TestEvidenceRefusesWithoutAReaderOrAScopeOfItsOwn(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); !errors.Is(err, task.ErrUnsupported) || len(f.opened) != 1 || f.opened[0].closes != 1 {
		t.Fatal("a client that reads no evidence", err, len(f.opened))
	}
	other := f.scope("task")
	other.Turn.OwnerID = "another"
	if _, err := f.handoff.Evidence(context.Background(), other, at); !errors.Is(err, task.ErrIdentity) || len(f.opened) != 1 {
		t.Fatal("another owner's turn", err, len(f.opened))
	}
	f.closed.Store(true)
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); !errors.Is(err, task.ErrUnavailable) || len(f.opened) != 1 {
		t.Fatal("a closed lifetime", err, len(f.opened))
	}
}

// Evidence has one place, beside the turnstile: a second read is given up at once
// and opens nothing.
func TestOneEvidenceReadAtATime(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	reading, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		return &evidenceClient{fixtureClient: client.(*fixtureClient), read: func(task.Binding, task.Reference) (clientport.TurnEvidence, error) {
			if reads.Add(1) == 1 {
				close(reading)
				<-release
			}
			return clientport.TurnEvidence{}, nil
		}}, nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.handoff.Evidence(context.Background(), f.scope("task"), at)
		done <- err
	}()
	<-reading
	_, second := f.handoff.Evidence(context.Background(), f.scope("task"), at)
	free := f.handoff.TryHold(context.Background())
	close(release)
	if first := <-done; first != nil || !errors.Is(second, task.ErrUnavailable) || free == nil || reads.Load() != 1 {
		t.Fatal(first, second, free == nil, reads.Load())
	}
	free()
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); err != nil || len(f.opened) != 2 {
		t.Fatal("the place was not given back", err, len(f.opened))
	}
}

// A client that does not close keeps the place, so such clients do not pile up.
func TestAnEvidenceClientThatDoesNotCloseIsTheLast(t *testing.T) {
	at := task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	f := newHandoffFixture(t)
	f.open = func(client clientport.ProfileClient) (clientport.ProfileClient, error) {
		opened := client.(*fixtureClient)
		opened.err = task.ErrUnknown
		return &evidenceClient{fixtureClient: opened, read: func(task.Binding, task.Reference) (clientport.TurnEvidence, error) {
			return clientport.TurnEvidence{CommandCount: 1}, nil
		}}, nil
	}
	if got, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); err != nil || got.CommandCount != 1 {
		t.Fatal("what was read is no less read", got, err)
	}
	if _, err := f.handoff.Evidence(context.Background(), f.scope("task"), at); !errors.Is(err, task.ErrUnavailable) || len(f.opened) != 1 || len(f.service.clients) != 1 {
		t.Fatal("another client beside one that did not close", err, len(f.opened), len(f.service.clients))
	}
}
