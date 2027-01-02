package ledger

import (
	"context"
	"errors"
	"sync"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestReadAnswersWhatIsStored(t *testing.T) {
	d := profile(t)
	s, kept := d.process()
	record, err := s.FindRecord(background)
	must(t, err)
	if record != nil {
		t.Fatal(record)
	}
	gone, cancel := context.WithCancel(background)
	cancel()
	if _, err := s.FindRecord(gone); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	kept.loaded = func() error { return repoport.ErrOperationUnsafe }
	if _, err := s.FindRecord(background); !errors.Is(err, errUnsafe) {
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
	got, err := c.FindRecord(ctx)
	if err != ErrUnavailable || got != nil {
		t.Fatal(got, err)
	}
}

// A cancelled query must stop before any journal IO.
type unused struct {
	repoport.Operations
	clientport.Lease
	clientport.Clock
	clientport.Log
}
