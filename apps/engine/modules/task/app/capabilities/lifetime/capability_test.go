package lifetime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// returned is a join of calls that all came back.
func returned(context.Context) bool { return true }

// joinedAll retires with every call back.
func joinedAll(shared *Capability) func(context.Context) error {
	return func(ctx context.Context) error { return shared.Retire(ctx, returned) }
}

// profileOpens is an opening that a case writes as a function.
type profileOpens func() (capabilityport.Profile, error)

func (f profileOpens) Open() (capabilityport.Profile, error) { return f() }

// opening is how a composition says whether its opening was plainly refused.
type opening struct {
	code    string
	refused bool
}

func (o *opening) Error() string { return o.code }

func (o *opening) Refused() bool { return o.refused }

type ending struct {
	capabilityport.Profile
	closes int
	err    error
}

func (e *ending) Close(context.Context) error { e.closes++; return e.err }

// stalled is a lifetime whose opening and whose end wait for the test.
type stalled struct {
	capabilityport.Profile
	entered chan struct{}
	release chan struct{}
	closes  atomic.Int32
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

// holding is a directory whose opening waits for the test.
type holding struct {
	working
	entered chan struct{}
	release chan struct{}
}

func (h *holding) OpenScratch(context.Context) (repoport.Scratch, error) {
	close(h.entered)
	<-h.release
	return repoport.Scratch{}, nil
}

type working struct {
	opens  int
	err    error
	closed []repoport.ScratchJoins
}

func (w *working) OpenScratch(ctx context.Context) (repoport.Scratch, error) {
	w.opens++
	if ctx.Err() != nil {
		return repoport.Scratch{}, ctx.Err()
	}
	return repoport.Scratch{
		Path:   "/private/scratch",
		Device: 1,
		Inode:  2,
	}, w.err
}

func (w *working) CloseScratch(_ context.Context, joins repoport.ScratchJoins) error {
	w.closed = append(w.closed, joins)
	return nil
}

// Nothing is opened by making the lifetime.
func TestNewOpensNothing(t *testing.T) {
	directory := &working{}
	New(directory, profileOpens(func() (capabilityport.Profile, error) { t.Fatal("opened by New"); return nil, nil }), systemclock.System{}, time.Now)
	if directory.opens != 0 {
		t.Fatal("a scratch nobody asked for was opened")
	}
}
