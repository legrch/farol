package audit

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/pkg/fake"
)

type nothing struct{}

func counted() (*calls, *fake.Timers) {
	timers := &fake.Timers{}
	return &calls{gate: &sync.Mutex{}, timers: timers}, timers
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
	c, _ := counted()
	var held context.Context
	if _, err := reading(t.Context(), c, func(ctx context.Context) (*nothing, error) { held = ctx; return nil, ErrExpired }); !errors.Is(err, ErrExpired) || held.Err() == nil {
		t.Fatal(err, held.Err())
	}
}

func TestAClosedCountTakesOnlyTheLastRecord(t *testing.T) {
	c, _ := counted()
	c.join(t.Context())
	did := func(context.Context, func() bool) (*nothing, error) { return &nothing{}, nil }
	if _, err := writing(t.Context(), c, did); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if got, err := begin(t.Context(), t.Context(), c, true, did); err != nil || got == nil {
		t.Fatal(got, err)
	}
}
