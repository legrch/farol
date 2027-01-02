package profile

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type observedClient struct {
	clientport.ProfileClient
	closes atomic.Int32
	close  func() error
}

func (c *observedClient) Close(context.Context) error {
	c.closes.Add(1)
	return c.close()
}

func TestAReplayLeavesAFreshObservationUninterrupted(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	failure := errors.New("original cleanup failed")
	observing, resume := make(chan struct{}), make(chan struct{})
	first := &observedClient{close: func() error { return failure }}
	second := &observedClient{close: func() error { return nil }}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) {
		if len(f.opened) == 1 {
			return first, nil
		}
		return second, nil
	}
	scope := f.scope("task")
	result := make(chan error, 1)
	go func() {
		result <- f.profile.Read(ctx, scope, func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error {
			close(observing)
			<-resume
			if first.closes.Load() != 0 {
				return domain.ErrUnknown
			}
			return nil
		})
	}()
	<-observing
	replay := scope
	replay.Turn.TurnID = "stored"
	err := f.profile.Read(ctx, replay, func(_ context.Context, _ capabilityport.HandoffTurn, route capabilityport.SelectedJournal) error {
		stored := &repoport.OperationRecord{
			Intent: task.Intent{
				OperationID: "stored-operation",
				TaskID:      scope.Turn.TaskID,
			},
			Settled: true,
		}
		f.routes[1].op = stored
		got, err := route.FindOperation(ctx, stored.Intent.OperationID)
		if got != stored {
			t.Fatal("replay did not find the stored operation")
		}
		return err
	})
	if err != nil || len(f.built) != 2 || f.built[0] != first || f.built[1] != second {
		t.Fatal("replay did not use its own turn", err)
	}
	close(resume)
	if err := <-result; err != nil {
		t.Fatal("fresh observation interrupted", err)
	}
	ended := f.profile.Close(ctx)
	again := f.profile.Close(ctx)
	if !errors.Is(ended, failure) || again != ended || first.closes.Load() != 1 || second.closes.Load() != 1 {
		t.Fatal(ended, again, first.closes.Load(), second.closes.Load())
	}
}

// Close ends a read that still runs: Farol does not wait for a provider to quit.
func TestCloseEndsAReadThatStillRuns(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	reading, closed := make(chan struct{}), make(chan struct{})
	c := &observedClient{close: func() error { close(closed); return nil }}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return c, nil }
	result := make(chan error, 1)
	go func() {
		result <- f.profile.Read(ctx, f.scope("task"), func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error {
			close(reading)
			<-closed
			return domain.ErrUnknown
		})
	}()
	<-reading
	if err := f.profile.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != domain.ErrUnknown || c.closes.Load() != 1 {
		t.Fatal(err, c.closes.Load())
	}
}

func TestOnlyTheLastBorrowerRetiresADetachedObserver(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	err := f.profile.Read(ctx, scope, func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error {
		calls := 0
		err := f.profile.Read(ctx, scope, func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error {
			calls++
			if calls == 1 {
				return domain.ErrUnknown
			}
			return nil
		})
		if err != nil || calls != 2 || len(f.opened) != 2 || f.opened[0].closes != 0 {
			t.Fatal("replacement interrupted a borrower", err, calls, f.events)
		}
		return domain.ErrUnknown
	})
	if err != domain.ErrUnknown || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.profile.observer == nil || f.profile.observer.c != f.opened[1] {
		t.Fatal("late failure retired the wrong observer", err, f.events)
	}
	if err := f.profile.release(ctx, f.opened[0]); err != nil || f.opened[0].closes != 1 {
		t.Fatal("retirement recreated a registration", err, f.events)
	}
}
