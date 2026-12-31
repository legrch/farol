package ledger

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestReadAnswersWhatIsStored(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	record, found, err := s.Read(background)
	must(t, err)
	if found || record != (operation.Record{}) {
		t.Fatal(record, found)
	}
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, _, err := s.Read(gone); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	kept.loaded = func() error { return repo.ErrOperationUnsafe }
	if _, _, err := s.Read(background); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
}

func TestACancelledReadReturnsNoOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	held := new(unused)
	c, err := New(Dependencies{
		Gate: &sync.Mutex{}, Records: held, Lease: held, Clock: held, Log: held,
		SaveObservation: func(context.Context, peer.Observation) error { t.Fatal("unexpected observation"); return nil },
	})
	must(t, err)
	if got, found, err := c.Read(ctx); err != ErrUnavailable || found || got != (operation.Record{}) {
		t.Fatal(got, found, err)
	}
}

// A cancelled query must stop before any journal IO.
type unused struct {
	repo.Operations
	client.Lease
	client.Clock
	client.Log
}
