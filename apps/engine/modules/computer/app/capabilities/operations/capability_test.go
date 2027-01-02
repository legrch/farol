package operations

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/fake"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

var start = time.UnixMilli(1_790_000_000_000)

// memory is the log in memory, with the failures a disk has.
type memory struct {
	repoport.Audit
	entries  []audit.Entry
	counters map[string]audit.Counters
	appends  int
	pruned   int
	ids      int
	// full refuses an append.
	full bool
}

func (m *memory) AppendEntries(entries []audit.Entry) error {
	m.appends++
	if m.full {
		return errors.New("disk full")
	}
	m.entries = append(m.entries, entries...)
	return nil
}

func (m *memory) PruneSegments() error {
	m.pruned++
	return nil
}

func (m *memory) ReadEntries(repoport.ReadEntriesParams) audit.Read {
	return audit.Read{
		Entries: slices.Clone(m.entries),
		Until:   start.Add(audit.Day).UnixMilli(),
	}
}

func (m *memory) FindMark([]string) *string { return nil }

func (m *memory) ListLabels() []audit.Label { return nil }

func (m *memory) SaveCounters(p repoport.SaveCountersParams) error {
	if m.counters == nil {
		m.counters = map[string]audit.Counters{}
	}
	m.counters[p.Writer] = p.Counters
	return nil
}

func (m *memory) WriterName() string { return "owner" }

func (m *memory) NewID() string {
	m.ids++
	text := strconv.Itoa(m.ids)
	return "99999999-0000-4000-8000-" + strings.Repeat("0", 12-len(text)) + text
}

type clock struct {
	now time.Time
}

func (c *clock) Now() time.Time { return c.now }

// logged is the owner of a log over store.
func logged(store repoport.Audit, now *clock) *auditcap.Capability {
	return auditcap.New(auditcap.Deps{
		Repository: store,
		Clock:      now,
		Limits:     audit.Kept,
		Generation: "generation",
		Gate:       &sync.Mutex{},
	})
}

func composed(t *testing.T) (*auditcap.Capability, *memory, *clock) {
	t.Helper()
	store, now := &memory{}, &clock{start}
	return logged(store, now), store, now
}

// event is one event of a sender whose operation is done.
func event() []byte {
	return fields.Marshal(audit.Own{
		Source:  "You",
		Kind:    "general.update",
		Outcome: "done",
	}.Event(start))
}

// stuck is a log whose appends wait until released.
type stuck struct {
	*memory
	entered chan struct{}
	release chan struct{}
}

func (s stuck) AppendEntries(entries []audit.Entry) error {
	s.entered <- struct{}{}
	<-s.release
	return s.memory.AppendEntries(entries)
}

func sticking(store *memory) stuck {
	return stuck{
		memory:  store,
		entered: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
}

// lasting is a lifetime over service whose timers a test fires.
func lasting(s *auditcap.Capability) (*Capability, *fake.Timers) {
	timers := &fake.Timers{}
	return New(context.Background(), Deps{
		Log:    s,
		Timers: timers,
		Gate:   &sync.Mutex{},
		Now:    func() time.Time { return start },
	}), timers
}

// expire fires the nth of the timers asked for with bound, once it is.
func expire(t *testing.T, timers *fake.Timers, bound time.Duration, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		seen := 0
		for i, each := range timers.Durations() {
			if each != bound {
				continue
			}
			if seen++; seen == n {
				if !timers.Fire(i, start) {
					t.Fatal("the wait was over", bound, n)
				}
				return
			}
		}
	}
	t.Fatal("nothing waits so long", bound, n)
}

// appending appends one done event.
func appending(t *testing.T, l *Capability) ([]string, error) {
	entries, _, err := l.Append(t.Context(), writer, []audit.Item{{Event: event()}}, nil)
	return entries, err
}

func phases(store *memory) (found []string) {
	for _, each := range store.entries {
		if each.Lifecycle != nil {
			found = append(found, each.Kind+" "+each.Lifecycle.Phase+" "+each.Outcome)
		}
	}
	return found
}

func TestWhileOneCallIsLateNoOtherBegins(t *testing.T) {
	_, store, now := composed(t)
	blocked := sticking(store)
	l, timers := lasting(logged(blocked, now))
	failed := make(chan error)
	go func() {
		_, err := appending(t, l)
		failed <- err
	}()
	<-blocked.entered
	expire(t, timers, callBound, 1)
	if err := <-failed; !errors.Is(err, ErrStalled) {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"append":   func() error { _, err := appending(t, l); return err },
		"label":    func() error { _, _, err := l.Label(t.Context(), false, nil); return err },
		"notice":   func() error { _, err := l.Notice(t.Context()); return err },
		"flush":    func() error { _, err := l.Flush(t.Context(), "", nil); return err },
		"drain":    func() error { _, _, err := l.Drain(t.Context(), "", nil); return err },
		"snapshot": func() error { _, err := l.Snapshot(t.Context(), "", "", ""); return err },
		"lookup":   func() error { _, _, _, err := l.Lookup(t.Context(), audit.LookupQuery{}, nil); return err },
	} {
		if err := call(); !errors.Is(err, errBusy) {
			t.Error(name, err)
		}
	}
	close(blocked.release)
	l.calls.join(t.Context())
	l.calls.closed = false
	if got, err := appending(t, l); err != nil || got[0] != audit.AppendKept || store.appends != 2 {
		t.Fatal(got, err, store.appends)
	}
}

func TestALaunchWithoutALogRunsNothingAndRefusesEveryCall(t *testing.T) {
	timers := &fake.Timers{}
	l := New(t.Context(), Deps{
		Log:    auditcap.New(auditcap.Deps{Gate: &sync.Mutex{}}),
		Timers: timers,
		Gate:   &sync.Mutex{},
	})
	if len(timers.Durations()) != 0 {
		t.Fatal("work without a log")
	}
	if _, _, err := l.Drain(t.Context(), "", nil); !refusedAs(err, "OPERATION_LOG_UNAVAILABLE") {
		t.Fatal(err)
	}
	l.Close()
	l.Stopped(true)
}

func TestTheWorkObservesUntilTheLifetimeCloses(t *testing.T) {
	s, store, now := composed(t)
	timers := &fake.Timers{}
	l := New(t.Context(), Deps{
		Log:    s,
		Timers: timers,
		Gate:   &sync.Mutex{},
		Stored: true,
	})
	now.now = now.now.Add(audit.Day)
	pruned := store.pruned
	expire(t, timers, tick, 1)
	// The turn that was asked for ends before the close does.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		s.Gate.Lock()
		turned := store.pruned > pruned
		s.Gate.Unlock()
		if turned {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no turn")
		}
	}
	l.Close()
	select {
	case <-l.runner.done:
	default:
		t.Fatal("still running")
	}
}

// refusedAs reports a classified failure with that code.
func refusedAs(err error, code string) bool {
	var classified *failure.Error
	return errors.As(err, &classified) && classified.Code() == code
}

type nothing struct{}

func counted() (*calls, *fake.Timers) {
	timers := &fake.Timers{}
	return &calls{
		gate:   &sync.Mutex{},
		timers: timers,
	}, timers
}

func TestAWriteOutlivesItsCallerAndAReadDoesNot(t *testing.T) {
	for _, writes := range []bool{true, false} {
		c, _ := counted()
		ctx, leave := context.WithCancel(t.Context())
		began, release, ended := make(chan context.Context, 1), make(chan struct{}), make(chan error, 1)
		serve := func(ctx context.Context, givenUp func() bool) (*nothing, error) {
			began <- ctx
			<-release
			if givenUp() {
				t.Error("a caller that left gave up nothing")
			}
			ended <- ctx.Err()
			return &nothing{}, nil
		}
		failed := make(chan error)
		go func() {
			var err error
			if writes {
				_, err = writing(ctx, c, serve)
			} else {
				_, err = reading(ctx, c, func(ctx context.Context) (*nothing, error) { return serve(ctx, func() bool { return false }) })
			}
			failed <- err
		}()
		<-began
		leave()
		if err := <-failed; !errors.Is(err, ErrStalled) {
			t.Fatal(err)
		}
		// Work whose caller left is under way and is not late.
		if _, err := writing(t.Context(), c, func(context.Context, func() bool) (*nothing, error) { return &nothing{}, nil }); err != nil {
			t.Fatal(err)
		}
		close(release)
		if err := <-ended; (err == nil) != writes {
			t.Fatal(writes, err)
		}
	}
}

func TestAnAnswerGivenUpStaysGivenUp(t *testing.T) {
	c, timers := counted()
	asked, release := make(chan struct{}), make(chan struct{})
	ended := make(chan bool, 1)
	failed := make(chan error)
	go func() {
		_, err := writing(t.Context(), c, func(_ context.Context, givenUp func() bool) (*nothing, error) {
			close(asked)
			<-release
			ended <- givenUp()
			return &nothing{}, nil
		})
		failed <- err
	}()
	<-asked
	expire(t, timers, callBound, 1)
	if err := <-failed; !errors.Is(err, ErrStalled) {
		t.Fatal(err)
	}
	close(release)
	if !<-ended {
		t.Fatal("the work was not told")
	}
	c.join(t.Context())
	if c.late != 0 || c.working != 0 {
		t.Fatal(c.late, c.working)
	}
}

// The work asked before the bound, so its writer is still answered after it.
func TestAnAnswerNotGivenUpIsWaitedFor(t *testing.T) {
	c, timers := counted()
	asked, release := make(chan struct{}), make(chan struct{})
	answered := make(chan error)
	go func() {
		_, err := writing(t.Context(), c, func(_ context.Context, givenUp func() bool) (*nothing, error) {
			if givenUp() {
				t.Error("given up before the bound")
			}
			close(asked)
			<-release
			return &nothing{}, nil
		})
		answered <- err
	}()
	<-asked
	expire(t, timers, callBound, 1)
	close(release)
	if err := <-answered; err != nil || c.late != 0 {
		t.Fatal(err, c.late)
	}
}

func TestAReadsContextEndsWithItsAnswer(t *testing.T) {
	broken := errors.New("broken")
	c, _ := counted()
	var held context.Context
	if _, err := reading(t.Context(), c, func(ctx context.Context) (*nothing, error) { held = ctx; return nil, broken }); !errors.Is(err, broken) || held.Err() == nil {
		t.Fatal(err, held.Err())
	}
}

func TestAClosedCountTakesOnlyTheLastRecord(t *testing.T) {
	c, _ := counted()
	c.join(t.Context())
	did := func(context.Context, func() bool) (*nothing, error) { return &nothing{}, nil }
	if _, err := writing(t.Context(), c, did); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	if got, err := begin(t.Context(), t.Context(), c, true, did); err != nil || got == nil {
		t.Fatal(got, err)
	}
}

func TestTheWorkEndsWithItsLifetime(t *testing.T) {
	lifetime, end := context.WithCancel(context.Background())
	timers := &fake.Timers{}
	work := run(lifetime, timers, func(context.Context) { t.Error("a turn without a tick") })
	end()
	if !work.stop(context.Background()) || !work.stop(context.Background()) || !timers.Stopped(0) {
		t.Fatal("still running")
	}
	var absent *runner
	if !absent.stop(context.Background()) {
		t.Fatal("nothing to stop")
	}
}

// A tick that waited beside the stop makes no turn, whichever is seen first.
func TestATickBesideTheStopMakesNoTurn(t *testing.T) {
	for range 50 {
		timers := &fake.Timers{}
		entered, release, turns := make(chan struct{}), make(chan struct{}), 0
		work := run(context.Background(), timers, func(context.Context) {
			if turns++; turns == 1 {
				close(entered)
				<-release
			}
		})
		expire(t, timers, tick, 1)
		<-entered
		expire(t, timers, tick, 1)
		stopped := make(chan bool)
		go func() { stopped <- work.stop(context.Background()) }()
		<-work.asked
		close(release)
		if !<-stopped || turns != 1 {
			t.Fatal(turns)
		}
	}
}

func TestStopLetsTheTurnInProgressFinishWithinItsBound(t *testing.T) {
	for _, outlasts := range []bool{false, true} {
		entered, release := make(chan context.Context), make(chan struct{})
		timers := &fake.Timers{}
		work := run(context.Background(), timers, func(ctx context.Context) {
			select {
			case entered <- ctx:
			case <-ctx.Done():
				return
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
		expire(t, timers, tick, 1)
		turn := <-entered
		bound, cancel := context.WithCancel(context.Background())
		stopped := make(chan bool)
		go func() { stopped <- work.stop(bound) }()
		<-work.asked
		if turn.Err() != nil {
			t.Fatal("the turn in progress was cancelled")
		}
		if outlasts {
			cancel()
		} else {
			close(release)
		}
		if <-stopped == outlasts {
			t.Fatal("outlasts", outlasts)
		}
		if outlasts {
			<-turn.Done()
		}
		<-work.done
		cancel()
	}
}
