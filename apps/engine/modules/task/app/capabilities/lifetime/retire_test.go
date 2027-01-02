package lifetime

import (
	"context"
	"errors"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestRetireDoesNotWaitForAStalledEndOrScratch(t *testing.T) {
	lifetime := &stalled{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	defer close(lifetime.release)
	directory := &working{}
	shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { return lifetime, nil }), systemclock.System{}, time.Now)
	if _, err := shared.Open(); err != nil {
		t.Fatal(err)
	}
	if err := retiredWithin(t, joinedAll(shared)); err != domain.ErrUnknown {
		t.Fatal("a stalled end was not told as unknown", err)
	}
	held := &holding{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	defer close(held.release)
	stuck := New(held, profileOpens(func() (capabilityport.Profile, error) { return nil, nil }), systemclock.System{}, time.Now)
	go func() { _, _ = stuck.Scratch(context.Background()) }()
	<-held.entered
	// The release has a budget of its own, which the caller's does not shorten.
	began := time.Now()
	for range 2 {
		if err := stuck.Retire(context.Background(), returned); !errors.Is(err, domain.ErrUnknown) {
			t.Fatal("an opening of the scratch that outlasts the release was not told", err)
		}
	}
	if took := time.Since(began); took < releaseBudget || took > 2*releaseBudget {
		t.Fatal("the release did not keep to its budget", took)
	}
}

// What an opening left in doubt reaches the end of the run; a plain refusal of
// the opening does not.
func TestRetireTellsAnOpeningItCannotCallRefused(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		unknown bool
	}{
		"refused":     {&opening{"TASK_RUNTIME_UNAVAILABLE", true}, false},
		"unavailable": {domain.ErrUnavailable, false},
		"unknown":     {&opening{"TASK_RUNTIME_OUTCOME_UNKNOWN", false}, true},
		"refused over a journal that did not close": {errors.Join(&opening{"TASK_RUNTIME_OWNER_UNAVAILABLE", true}, domain.ErrUnknown), true},
		"anything else": {domain.ErrState, true},
	} {
		directory := &working{}
		shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { return nil, c.err }), systemclock.System{}, time.Now)
		if _, err := shared.Open(); err != c.err {
			t.Fatal(name, err)
		}
		if _, err := shared.Scratch(context.Background()); err != nil {
			t.Fatal(name, err)
		}
		err := shared.Retire(context.Background(), returned)
		if errors.Is(err, domain.ErrUnknown) != c.unknown || !c.unknown && err != nil {
			t.Fatal(name, "told", err)
		}
		if directory.closed[0].ClientsExited == c.unknown {
			t.Fatal(name, "the scratch was told", directory.closed)
		}
	}
}

func TestRetireOpensNothingAndFailuresAreKept(t *testing.T) {
	directory := &working{err: domain.ErrState}
	opens := 0
	refused := &opening{"TASK_RUNTIME_UNAVAILABLE", true}
	shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { opens++; return nil, refused }), systemclock.System{}, time.Now)
	for range 2 {
		if got, err := shared.Open(); got != nil || err != error(refused) {
			t.Fatal(got, err)
		}
		if _, err := shared.Scratch(context.Background()); err != domain.ErrState {
			t.Fatal(err)
		}
	}
	if opens != 1 || directory.opens != 1 {
		t.Fatal("a failed opening was tried again", opens, directory.opens)
	}
	unopened := &working{}
	untouched := New(unopened, profileOpens(func() (capabilityport.Profile, error) { t.Fatal("opened to retire"); return nil, nil }), systemclock.System{}, time.Now)
	for _, s := range []*Capability{shared, untouched} {
		if err := s.Retire(context.Background(), returned); err != nil {
			t.Fatal(err)
		}
	}
	if unopened.opens != 0 || len(unopened.closed) != 0 {
		t.Fatal("a scratch nobody asked for was opened or released", unopened.opens, unopened.closed)
	}
}

func TestAClientThatMayRunOnIsNotCalledJoined(t *testing.T) {
	directory, lifetime := &working{}, &ending{err: domain.ErrUnknown}
	shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { return lifetime, domain.ErrState }), systemclock.System{}, time.Now)
	// A lifetime answered beside an error is still ended.
	if got, err := shared.Open(); got != lifetime || err != domain.ErrState {
		t.Fatal(got, err)
	}
	if _, err := shared.Scratch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := shared.Retire(context.Background(), returned); !errors.Is(err, domain.ErrUnknown) || lifetime.closes != 1 {
		t.Fatal(err, lifetime.closes)
	}
	if len(directory.closed) != 1 || directory.closed[0] != (repoport.ScratchJoins{CallsReturned: true}) {
		t.Fatal(directory.closed)
	}
}

// lateNotification is a bounded context whose notification is still on its way.
type lateNotification struct {
	context.Context
	deadline time.Time
}

func (c lateNotification) Deadline() (time.Time, bool) { return c.deadline, true }

func TestALateReleaseIsUnknownBeforeTheDeadlineIsNotified(t *testing.T) {
	began := time.Unix(100, 0)
	for name, c := range map[string]struct {
		took    time.Duration
		unknown bool
	}{
		"in time":         {releaseBudget - time.Nanosecond, false},
		"at the deadline": {releaseBudget, true},
		"late":            {releaseBudget + time.Second, true},
	} {
		directory := &working{}
		bounded := func(ctx context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
			return lateNotification{ctx, began.Add(budget)}, func() {}
		}
		shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { return nil, nil }), retireTimeout(bounded), func() time.Time { return began.Add(c.took) })
		if _, err := shared.Scratch(context.Background()); err != nil {
			t.Fatal(name, err)
		}
		for range 2 {
			if err := shared.Retire(context.Background(), returned); errors.Is(err, domain.ErrUnknown) != c.unknown || !c.unknown && err != nil {
				t.Fatal(name, "told", err)
			}
		}
		if len(directory.closed) != 1 {
			t.Fatal(name, "released", len(directory.closed), "times")
		}
	}
}

type retireTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

func (f retireTimeout) WithTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return f(ctx, limit)
}

func (retireTimeout) WithDeadline(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, end)
}
