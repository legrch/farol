package profile

import (
	"context"
	"errors"
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/domain/task"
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
