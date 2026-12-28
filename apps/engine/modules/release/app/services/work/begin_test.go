package work

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestATaskOutsideTheSetIsNoTask(t *testing.T) {
	s := service()
	if got, err := s.Begin(t.Context(), BeginCommand{}); got != nil || !errors.Is(err, errNoTask) || s.last != nil || s.aside != nil {
		t.Error(got, err)
	}
}

func TestAWorkWithoutANameDoesNotBegin(t *testing.T) {
	s := service()
	s.NewID = func() (string, error) { return "", errors.New("no entropy") }
	if got, err := s.Begin(t.Context(), BeginCommand{Work: Settle(done, command{})}); got != nil || !errors.Is(err, ErrUnavailable) || s.last != nil {
		t.Error(got, err)
	}
}

func TestOneWorkAtATimeAndASweepBesideIt(t *testing.T) {
	b := benchOf(t)
	release := make(chan struct{})
	first := b.start(downloading(func(context.Context, fetch) error { <-release; return nil }))
	aside := b.start(sweeping(func(context.Context) error { <-release; return nil }))
	for name, task := range all(done) {
		if _, err := b.Begin(t.Context(), BeginCommand{Work: task}); !errors.Is(err, ErrBusy) {
			t.Error(name, err)
		}
	}
	close(release)
	if b.end(first).State != Done || b.end(aside).State != Done {
		t.Error("the refused ones took their place")
	}
	if at := b.end(b.start(Settle(done, command{"next"}))); at.State != Done {
		t.Errorf("%+v", at)
	}
}

// The caller leaves with its answer, and the work goes on.
func TestAWorkOutlivesItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		ctx, leave := context.WithCancel(t.Context())
		release := make(chan struct{})
		begun, err := b.Begin(ctx, BeginCommand{Work: Settle(func(ctx context.Context, _ command) (*result, error) {
			<-release
			return &result{}, ctx.Err()
		}, command{})})
		if err != nil {
			t.Fatal(err)
		}
		leave()
		synctest.Wait()
		close(release)
		if at := b.end(begun.Work); at.State != Done {
			t.Errorf("%+v", at)
		}
	})
}

func TestAFailureKeepsItsWordsAndAnyOtherIsUncertain(t *testing.T) {
	b := benchOf(t)
	said := &delivery.Failure{Code: delivery.NoRoom, Reason: "why", RetryAt: 1700}
	fail := func(err error) *WaitResult {
		return b.end(b.start(Retain(func(context.Context, command) (*result, error) { return nil, err }, command{})))
	}
	if at := fail(errors.Join(errors.New("around"), said)); at.State != Failed || at.Failure != said {
		t.Errorf("%+v", at)
	}
	b.failed(fail(errors.New("late")), delivery.StagingUnknown, true)
}
