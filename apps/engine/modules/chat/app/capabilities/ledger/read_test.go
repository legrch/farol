package ledger

import (
	"context"
	"errors"
	"sync"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	kept.loaded = func() error { return repoport.ErrOperationUnsafe }
	if _, _, err := s.Read(background); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
}

func TestACancelledReadReturnsNoOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	held := new(unused)
	c, err := New(Deps{
		Gate:            &sync.Mutex{},
		Records:         held,
		Lease:           held,
		Clock:           held,
		Log:             held,
		SaveObservation: func(context.Context, peerport.Observation) error { t.Fatal("unexpected observation"); return nil },
	})
	must(t, err)
	if got, found, err := c.Read(ctx); err != ErrUnavailable || found || got != (operation.Record{}) {
		t.Fatal(got, found, err)
	}
}

// A cancelled query must stop before any journal IO.
type unused struct {
	repoport.Operations
	clientport.Lease
	clientport.Clock
	clientport.Log
}
