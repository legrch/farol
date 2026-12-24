package selection

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCloseBeforeTheLazyOpeningOpensNothing(t *testing.T) {
	f := newFixture(t)
	if _, err := f.close(); err != nil {
		t.Fatal(err)
	}
	out, err := f.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if f.profiles.opens.Load() != 0 || f.directory.opens.Load() != 0 || f.directory.closes.Load() != 1 {
		t.Fatal("closed lazy owner opened resources")
	}
	var unselected *Service
	if out, err := unselected.Close(context.Background(), CloseCommand{}); out == nil || err != nil {
		t.Fatal("an unselected read has something to close", out, err)
	}
}

func TestCloseJoinsTheOriginalOpening(t *testing.T) {
	f := newFixture(t)
	f.profiles.err = task.ErrUnknown
	f.block()
	read := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); read <- err }()
	await(t, f.profiles.entered)
	closed := make(chan error, 1)
	go func() { _, err := f.close(); closed <- err }()
	await(t, f.profiles.lifetime.Done())
	select {
	case err := <-closed:
		t.Fatal("original opening was not joined", err)
	default:
	}
	f.release()
	if err := <-closed; !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unknown original opening became known", err)
	}
	if err := <-read; err == nil {
		t.Fatal("late original opening disclosed data")
	}
	if f.profiles.opens.Load() != 1 || f.source.closes.Load() != 1 {
		t.Fatal("opening race lost original ownership")
	}
}

// A shut read takes no first call, and one already opening is waited for.
func TestShutTakesNoMoreReadsAndJoinsTheOpeningUnderWay(t *testing.T) {
	shutting := func(s *Service) error {
		_, err := s.Shut(context.Background(), ShutCommand{})
		return err
	}
	untouched := newFixture(t)
	if err := shutting(untouched.service); err != nil {
		t.Fatal(err)
	}
	out, err := untouched.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if _, err := untouched.close(); err != nil || untouched.profiles.opens.Load() != 0 || !untouched.directory.joins.OriginalClientExit {
		t.Fatal("a shut read opened something or could not be closed", err)
	}
	f := newFixture(t)
	f.block()
	read := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); read <- err }()
	await(t, f.profiles.entered)
	shut := make(chan struct{})
	var unjoined error
	go func() { unjoined = shutting(f.service); close(shut) }()
	select {
	case <-shut:
		t.Fatal("the opening under way was not waited for")
	case <-time.After(50 * time.Millisecond):
	}
	f.release()
	await(t, shut)
	if unjoined != nil {
		t.Fatal(unjoined)
	}
	if err := <-read; err != nil {
		t.Fatal("the read that was under way was cut", err)
	}
	out, err = f.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if _, err := f.close(); err != nil {
		t.Fatal(err)
	}
	var unselected *Service
	if err := shutting(unselected); err != nil {
		t.Fatal(err)
	}
}

func TestCloseRetainsAnOpeningThatOutlastsTheBudget(t *testing.T) {
	f := newFixture(t)
	f.block()
	read := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); read <- err }()
	await(t, f.profiles.entered)
	if _, err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("unjoined original opening became known cleanup", err)
	}
	if f.source.closes.Load() != 0 {
		t.Fatal("source closed before the original opening returned it")
	}
	f.release()
	if err := <-read; err == nil {
		t.Fatal("late original opening disclosed data")
	}
	await(t, f.directory.released)
	if f.source.closes.Load() != 1 {
		t.Fatal("late original opening was not retained and closed")
	}
	if _, err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("late completion erased the original unknown outcome", err)
	}
}

func TestCloseDrainsHandlersBeforeScratchReleaseAndRefusesLateRead(t *testing.T) {
	f := newFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var handling context.Context
	f.source.reader = readerFunc(func(ctx context.Context, _ bool) (*client.SelectedThread, error) {
		handling = ctx
		close(entered)
		<-release
		return &client.SelectedThread{Text: "late"}, nil
	})
	type answer struct {
		out *ReadResult
		err error
	}
	read := make(chan answer, 1)
	go func() {
		out, err := f.read(context.Background())
		read <- answer{out, err}
	}()
	await(t, entered)
	closed := make(chan error, 1)
	go func() { _, err := f.close(); closed <- err }()
	await(t, handling.Done())
	out, err := f.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	select {
	case err := <-closed:
		t.Fatal("cleanup completed with an original handler running", err)
	default:
	}
	if f.directory.closes.Load() != 0 {
		t.Fatal("scratch released before handler drain")
	}
	close(release)
	late := <-read
	refused(t, late.out, late.err, task.ErrUnavailable)
	if err := <-closed; err != nil {
		t.Fatal("joined cleanup failed", err)
	}
	if !f.directory.joins.ReadHandlersDrained {
		t.Fatal("drain proof was lost")
	}
	if _, err := f.close(); err != nil || f.source.closes.Load() != 1 || f.directory.closes.Load() != 1 {
		t.Fatal("cleanup repeated", err)
	}
}

func TestCloseSpendsOneFirstBudgetAndNeverRearms(t *testing.T) {
	f := newFixture(t)
	f.block()
	read := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); read <- err }()
	await(t, f.profiles.entered)
	// A caller's ended context neither shortens nor renews the budget.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if _, err := f.service.Close(cancelled, CloseCommand{}); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("missing original registration became known cleanup", err)
	}
	if spent := time.Since(started); spent < cleanupBudget-100*time.Millisecond || spent > cleanupBudget+time.Second {
		t.Fatal("first bounded cleanup did not spend its own budget", spent)
	}
	deadline, _ := f.service.closeContext.Deadline()
	f.release()
	<-read
	await(t, f.directory.released)
	if _, err := f.close(); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("late completion erased the original unknown outcome", err)
	}
	next, _ := f.service.closeContext.Deadline()
	passed, _ := f.directory.budget.Deadline()
	if next != deadline || passed != deadline || f.directory.budget.Err() == nil || f.source.closes.Load() != 1 {
		t.Fatal("cleanup renewed its deadline or original")
	}
}

// Done publishes the completed proof at the moment the deadline is observed, so
// both select cases are ready together.
type racingBudget struct {
	context.Context
	complete func()
}

func (c racingBudget) Done() <-chan struct{} {
	c.complete()
	done := make(chan struct{})
	close(done)
	return done
}

func TestCloseCompletedProofBeatsASimultaneousDeadline(t *testing.T) {
	for i := 0; i < 64; i++ {
		s := New(context.Background(), dependencies(nil, nil))
		s.closing, s.closeDone = true, make(chan struct{})
		var once sync.Once
		s.closeContext = racingBudget{context.Background(), func() { once.Do(func() { close(s.closeDone) }) }}
		if _, err := s.Close(context.Background(), CloseCommand{}); err != nil {
			t.Fatal("completed proof lost to a simultaneous deadline", err)
		}
	}
}

func TestCloseJoinedHandlersBeatAnExpiredBudget(t *testing.T) {
	for i := 0; i < 64; i++ {
		directory := &fakeDirectory{released: make(chan struct{})}
		s := New(context.Background(), dependencies(directory, nil))
		s.closing, s.closeDone = true, make(chan struct{})
		close(s.drained)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		s.cleanup(ctx, cancel)
		if !errors.Is(s.closeErr, task.ErrUnknown) || !directory.joins.ReadHandlersDrained {
			t.Fatal("drained handlers were reported as running", s.closeErr)
		}
	}
}

func TestCloseSeparatesOnlyAProvedPreClientRefusal(t *testing.T) {
	for _, kind := range []string{"proved", "claimed", "unknown", "reader", "cancelled", "ended", "release"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			reader := f.source.reader
			f.source.reader, f.source.err, f.source.unattempted = nil, task.ErrUnavailable, true
			want, classified := error(task.ErrUnavailable), task.ErrUnavailable
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			parent, end := context.WithCancel(context.Background())
			defer end()
			f.service = New(parent, dependencies(f.directory, f.profiles))
			switch kind {
			case "proved":
				classified = nil
			case "claimed":
				f.source.unattempted = false
			case "unknown":
				f.source.err, want, classified = task.ErrUnknown, task.ErrUnknown, task.ErrUnknown
			case "reader":
				f.source.reader = reader
			case "cancelled":
				f.source.selecting = cancel
			case "ended":
				f.source.selecting = end
			case "release":
				f.directory.closeErr = errors.New("unknown release")
				classified = f.directory.closeErr
			}
			out, err := f.read(ctx)
			// A cancelled caller may observe either the cancellation or the failure.
			if kind == "cancelled" || kind == "ended" {
				if out != nil || err == nil {
					t.Fatal("cancelled opening disclosed", out, err)
				}
			} else {
				refused(t, out, err, want)
			}
			_, closeErr := f.close()
			if classified == nil && closeErr != nil || classified != nil && !errors.Is(closeErr, classified) {
				t.Fatal("cleanup misclassified the opening refusal", closeErr)
			}
			if f.source.closes.Load() != 1 || f.directory.closes.Load() != 1 {
				t.Fatal("cleanup replaced or lost an original")
			}
		})
	}
}

func TestCloseNeverClaimsAnUnprovedClientExit(t *testing.T) {
	for _, kind := range []string{"proved", "close-failure", "no-source", "never-opened"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			switch kind {
			case "close-failure":
				f.source.closeErr = errors.New("unproved exit")
			case "no-source":
				f.profiles.source, f.profiles.err = nil, task.ErrUnknown
			}
			if kind != "never-opened" {
				_, _ = f.read(context.Background())
			}
			_, err := f.close()
			proved := kind == "proved" || kind == "never-opened"
			if f.directory.joins.OriginalClientExit != proved || errors.Is(err, task.ErrUnknown) == proved {
				t.Fatal("client exit was invented or lost", f.directory.joins, err)
			}
		})
	}
}

// The notification of the passed deadline is still on its way.
type lateNotification struct {
	context.Context
	deadline time.Time
}

func (c lateNotification) Deadline() (time.Time, bool) { return c.deadline, true }

func TestCloseLateFinishBeforeTheDeadlineNotificationStaysUnknown(t *testing.T) {
	for late, budget := range map[bool]time.Duration{true: -time.Second, false: time.Minute} {
		s := New(context.Background(), dependencies(&fakeDirectory{released: make(chan struct{})}, nil))
		s.closing, s.closeDone = true, make(chan struct{})
		close(s.drained)
		s.cleanup(lateNotification{context.Background(), time.Now().Add(budget)}, func() {})
		if errors.Is(s.closeErr, task.ErrUnknown) != late {
			t.Fatal("late", late, "cleanup reported", s.closeErr)
		}
	}
}
