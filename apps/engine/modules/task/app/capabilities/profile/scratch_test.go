package profile

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type working struct {
	opens  int
	err    error
	closed []store.ScratchJoins
}

func (w *working) Open(ctx context.Context) (store.Scratch, error) {
	w.opens++
	if ctx.Err() != nil {
		return store.Scratch{}, ctx.Err()
	}
	return store.Scratch{Path: "/private/scratch", Device: 1, Inode: 2}, w.err
}

func (w *working) Close(_ context.Context, joins store.ScratchJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

func TestOneLifetimeAndOneScratchServeBothUsers(t *testing.T) {
	directory, lifetime := &working{}, &ending{}
	opens := 0
	shared := NewShared(directory, func() (*ending, error) { opens++; return lifetime, nil }, context.WithTimeout)
	var both sync.WaitGroup
	for range 8 {
		both.Add(1)
		go func() {
			defer both.Done()
			if got, err := shared.Open(); got != lifetime || err != nil {
				t.Error(got, err)
			}
		}()
	}
	both.Wait()
	// The call that happened to open the scratch may end; the directory stays.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	first, err := shared.Scratch(ended)
	second, again := shared.Scratch(context.Background())
	if opens != 1 || directory.opens != 1 || err != nil || again != nil || first != second || first.Path == "" {
		t.Fatal(opens, directory.opens, err, again)
	}
	if err := shared.Retire(context.Background(), returned); err != nil || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if err := shared.Retire(context.Background(), returned); err != nil {
		t.Fatal("asked again", err)
	}
	if clean := (store.ScratchJoins{ClientsExited: true, CallsReturned: true}); len(directory.closed) != 1 || directory.closed[0] != clean {
		t.Fatal("a clean end releases the scratch once", directory.closed)
	}
	if got, err := shared.Open(); got != nil || err != task.ErrUnavailable {
		t.Fatal("reopened", got, err)
	}
	if _, err := shared.Scratch(context.Background()); err != task.ErrUnavailable {
		t.Fatal("the scratch opened after the run", err)
	}
}

func TestAClientThatMayRunOnIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &ending{err: task.ErrUnknown}
	shared := NewShared(directory, func() (*ending, error) { return lifetime, task.ErrState }, context.WithTimeout)
	// A lifetime answered beside an error is still ended.
	if got, err := shared.Open(); got != lifetime || err != task.ErrState {
		t.Fatal(got, err)
	}
	if _, err := shared.Scratch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := shared.Retire(context.Background(), returned); !errors.Is(err, task.ErrUnknown) || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if len(directory.closed) != 1 || directory.closed[0] != (store.ScratchJoins{CallsReturned: true}) {
		t.Fatal(directory.closed)
	}
}
