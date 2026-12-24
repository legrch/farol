package handoff

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/store"
	"github.com/legrch/farol/modules/task/domain/task"
)

type ending struct {
	closes int
	err    error
}

func (e *ending) Close(context.Context) error { e.closes++; return e.err }

type working struct {
	opens  int
	err    error
	closed []store.SelectedJoins
}

func (w *working) Open(ctx context.Context) (store.SelectedScratch, error) {
	w.opens++
	if ctx.Err() != nil {
		return store.SelectedScratch{}, ctx.Err()
	}
	return store.SelectedScratch{Path: "/private/scratch", Device: 1, Inode: 2}, w.err
}
func (w *working) Close(_ context.Context, joins store.SelectedJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

func TestOneLifetimeAndOneScratchServeBothUsers(t *testing.T) {
	directory, lifetime := &working{}, &ending{}
	opens := 0
	shared := NewShared(directory, func() (*ending, error) { opens++; return lifetime, nil })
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
	first, err := shared.Scratch().Open(ended)
	second, again := shared.Scratch().Open(context.Background())
	if opens != 1 || directory.opens != 1 || err != nil || again != nil || first != second || first.Path == "" {
		t.Fatal(opens, directory.opens, err, again)
	}
	if err := shared.Retire(context.Background()); err != nil || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if got, err := shared.Open(); got != nil || err != task.ErrUnavailable {
		t.Fatal("reopened", got, err)
	}
	if _, err := shared.Scratch().Open(context.Background()); err != task.ErrUnavailable {
		t.Fatal("the scratch opened after the run", err)
	}
	if err := shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true}); err != nil ||
		directory.closed[0] != (store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true}) {
		t.Fatal(err, directory.closed)
	}
}

func TestAClientThatMayRunOnIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &ending{err: task.ErrUnknown}
	shared := NewShared(directory, func() (*ending, error) { return lifetime, task.ErrState })
	// A lifetime answered beside an error is still ended.
	if got, err := shared.Open(); got != lifetime || err != task.ErrState {
		t.Fatal(got, err)
	}
	if err := shared.Retire(context.Background()); err != task.ErrUnknown || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0] != (store.SelectedJoins{ReadHandlersDrained: true}) {
		t.Fatal(directory.closed)
	}
}

func TestRetireOpensNothingAndFailuresAreKept(t *testing.T) {
	directory := &working{err: task.ErrState}
	opens := 0
	shared := NewShared(directory, func() (*ending, error) { opens++; return nil, task.ErrState })
	for range 2 {
		if got, err := shared.Open(); got != nil || err != task.ErrState {
			t.Fatal(got, err)
		}
		if _, err := shared.Scratch().Open(context.Background()); err != task.ErrState {
			t.Fatal(err)
		}
	}
	if opens != 1 || directory.opens != 1 {
		t.Fatal("a failed opening was tried again", opens, directory.opens)
	}
	untouched := NewShared(&working{}, func() (*ending, error) { t.Fatal("opened to retire"); return nil, nil })
	for _, s := range []*Shared[*ending]{shared, untouched} {
		if err := s.Retire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
