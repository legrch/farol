package profile

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// returned is a join of calls that all came back.
func returned(context.Context) bool { return true }

// joinedAll retires with every call back.
func joinedAll[L Lifetime](shared *Shared[L]) func(context.Context) error {
	return func(ctx context.Context) error { return shared.Retire(ctx, returned) }
}

// opening is how a composition says whether its opening was plainly refused.
type opening struct {
	code    string
	refused bool
}

func (o *opening) Error() string { return o.code }
func (o *opening) Refused() bool { return o.refused }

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
	first, err := shared.Scratch().Open(ended)
	second, again := shared.Scratch().Open(context.Background())
	if opens != 1 || directory.opens != 1 || err != nil || again != nil || first != second || first.Path == "" {
		t.Fatal(opens, directory.opens, err, again)
	}
	if err := shared.Retire(context.Background(), returned); err != nil || lifetime.closes != 1 {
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
	shared := NewShared(directory, func() (*ending, error) { return lifetime, task.ErrState }, context.WithTimeout)
	// A lifetime answered beside an error is still ended.
	if got, err := shared.Open(); got != lifetime || err != task.ErrState {
		t.Fatal(got, err)
	}
	if err := shared.Retire(context.Background(), returned); !errors.Is(err, task.ErrUnknown) || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0] != (store.SelectedJoins{ReadHandlersDrained: true}) {
		t.Fatal(directory.closed)
	}
}

// stalled is a lifetime whose opening and whose end wait for the test.
type stalled struct {
	entered, release chan struct{}
	closes           atomic.Int32
}

func (s *stalled) Close(context.Context) error {
	s.closes.Add(1)
	if s.entered != nil {
		close(s.entered)
		<-s.release
	}
	return nil
}

// retiredWithin runs Retire under a short budget and refuses one that outlasts it.
func retiredWithin(t *testing.T, retire func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- retire(ctx) }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Retire waited past its budget")
		return nil
	}
}

func TestRetireDoesNotWaitForAStalledOpeningAndTheOpenerEndsWhatArrives(t *testing.T) {
	directory, lifetime := &working{}, &stalled{}
	entered, release := make(chan struct{}), make(chan struct{})
	shared := NewShared(directory, func() (*stalled, error) { close(entered); <-release; return lifetime, nil }, context.WithTimeout)
	opened := make(chan error, 2)
	go func() { _, err := shared.Open(); opened <- err }()
	<-entered
	go func() { _, err := shared.Open(); opened <- err }()
	if err := retiredWithin(t, joinedAll(shared)); err != task.ErrUnknown {
		t.Fatal("a stalled opening was not told as unknown", err)
	}
	_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
	if directory.closed[0].OriginalClientExit {
		t.Fatal("the scratch of an opening still under way was called joined", directory.closed)
	}
	close(release)
	for range 2 {
		if err := <-opened; err != task.ErrUnavailable {
			t.Fatal("a lifetime that arrived after the end was handed out", err)
		}
	}
	if lifetime.closes.Load() != 1 {
		t.Fatal("the late lifetime was not ended", lifetime.closes.Load())
	}
}

func TestRetireDoesNotWaitForAStalledEndOrScratch(t *testing.T) {
	lifetime := &stalled{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(lifetime.release)
	directory := &working{}
	shared := NewShared(directory, func() (*stalled, error) { return lifetime, nil }, context.WithTimeout)
	if _, err := shared.Open(); err != nil {
		t.Fatal(err)
	}
	if err := retiredWithin(t, joinedAll(shared)); err != task.ErrUnknown {
		t.Fatal("a stalled end was not told as unknown", err)
	}
	held := &holding{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(held.release)
	stuck := NewShared(held, func() (*stalled, error) { return nil, nil }, context.WithTimeout)
	go func() { _, _ = stuck.Scratch().Open(context.Background()) }()
	<-held.entered
	if err := retiredWithin(t, joinedAll(stuck)); err != nil {
		t.Fatal("the end waited for the scratch", err)
	}
}

// holding is a directory whose opening waits for the test.
type holding struct {
	working
	entered, release chan struct{}
}

func (h *holding) Open(context.Context) (store.SelectedScratch, error) {
	close(h.entered)
	<-h.release
	return store.SelectedScratch{}, nil
}

// What an opening left in doubt reaches the end of the run; a plain refusal of
// the opening does not.
func TestRetireTellsAnOpeningItCannotCallRefused(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		unknown bool
	}{
		"refused":     {&opening{"TASK_RUNTIME_UNAVAILABLE", true}, false},
		"unavailable": {task.ErrUnavailable, false},
		"unknown":     {&opening{"TASK_RUNTIME_OUTCOME_UNKNOWN", false}, true},
		"refused over a journal that did not close": {errors.Join(&opening{"TASK_RUNTIME_OWNER_UNAVAILABLE", true}, task.ErrUnknown), true},
		"anything else": {task.ErrState, true},
	} {
		directory := &working{}
		shared := NewShared(directory, func() (*ending, error) { return nil, c.err }, context.WithTimeout)
		if _, err := shared.Open(); err != c.err {
			t.Fatal(name, err)
		}
		err := shared.Retire(context.Background(), returned)
		if errors.Is(err, task.ErrUnknown) != c.unknown || !c.unknown && err != nil {
			t.Fatal(name, "told", err)
		}
		_ = shared.Scratch().Close(context.Background(), store.SelectedJoins{OriginalClientExit: true, ReadHandlersDrained: true})
		if directory.closed[0].OriginalClientExit == c.unknown {
			t.Fatal(name, "the scratch was told", directory.closed)
		}
	}
}

func TestRetireOpensNothingAndFailuresAreKept(t *testing.T) {
	directory := &working{err: task.ErrState}
	opens := 0
	refused := &opening{"TASK_RUNTIME_UNAVAILABLE", true}
	shared := NewShared(directory, func() (*ending, error) { opens++; return nil, refused }, context.WithTimeout)
	for range 2 {
		if got, err := shared.Open(); got != nil || err != error(refused) {
			t.Fatal(got, err)
		}
		if _, err := shared.Scratch().Open(context.Background()); err != task.ErrState {
			t.Fatal(err)
		}
	}
	if opens != 1 || directory.opens != 1 {
		t.Fatal("a failed opening was tried again", opens, directory.opens)
	}
	untouched := NewShared(&working{}, func() (*ending, error) { t.Fatal("opened to retire"); return nil, nil }, context.WithTimeout)
	for _, s := range []*Shared[*ending]{shared, untouched} {
		if err := s.Retire(context.Background(), returned); err != nil {
			t.Fatal(err)
		}
	}
}
