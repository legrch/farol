package profile

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestReadBindsOneRunAndReplacesALostClientOnce(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	read := func(answer error, times int) {
		t.Helper()
		calls := 0
		err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			calls++
			return answer
		})
		if err != answer || calls != times {
			t.Fatal(err, calls)
		}
	}
	read(nil, 1)
	read(task.ErrConflict, 1)
	if len(f.opened) != 1 || f.effects[0] || f.dispatch(ctx, task.Intent{}) != task.ErrUnsupported {
		t.Fatal("read client replaced or able to dispatch")
	}
	scope.Turn.TurnID = "another"
	read(nil, 1)
	scope = f.scope("other")
	read(nil, 1)
	scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	read(nil, 1)
	// Only a client that was there before may have lost its connection.
	read(task.ErrUnknown, 2)
	if len(f.opened) != 5 || len(f.retained(t).Clients) != 0 {
		t.Fatal("client crossed runs or grants", len(f.opened))
	}
	for _, client := range f.opened {
		if client.closes != 1 {
			t.Fatal("client not retired once")
		}
	}
	read(task.ErrUnknown, 1)
	if len(f.opened) != 6 {
		t.Fatal("lost client reused")
	}
}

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
		result <- f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			close(observing)
			<-resume
			if first.closes.Load() != 0 {
				return task.ErrUnknown
			}
			return nil
		})
	}()
	<-observing
	replay := scope
	replay.Turn.TurnID = "stored"
	err := f.handoff.Read(ctx, replay, func(_ context.Context, _ capability.HandoffTurn, route repo.SelectedJournal) error {
		stored := &repo.Operation{Intent: task.Intent{OperationID: "stored-operation", TaskID: scope.Turn.TaskID}, Settled: true}
		f.routes[1].op = stored
		got, err := route.Lookup(ctx, stored.Intent.OperationID)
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
	_, ended := f.service.Close(ctx, CloseCommand{})
	_, again := f.service.Close(ctx, CloseCommand{})
	if !errors.Is(ended, failure) || again != ended || first.closes.Load() != 1 || second.closes.Load() != 1 {
		t.Fatal(ended, again, first.closes.Load(), second.closes.Load())
	}
}

// Close ends a read that still runs: Farol does not wait for a provider to quit.
func TestCloseEndsAReadThatStillRuns(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	reading, closed := make(chan struct{}), make(chan struct{})
	client := &observedClient{close: func() error { close(closed); return nil }}
	f.open = func(clientport.ProfileClient) (clientport.ProfileClient, error) { return client, nil }
	result := make(chan error, 1)
	go func() {
		result <- f.handoff.Read(ctx, f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			close(reading)
			<-closed
			return task.ErrUnknown
		})
	}()
	<-reading
	if _, err := f.service.Close(ctx, CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != task.ErrUnknown || client.closes.Load() != 1 {
		t.Fatal(err, client.closes.Load())
	}
}

func TestOnlyTheLastBorrowerRetiresADetachedObserver(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	scope := f.scope("task")
	err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
		calls := 0
		err := f.handoff.Read(ctx, scope, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
			calls++
			if calls == 1 {
				return task.ErrUnknown
			}
			return nil
		})
		if err != nil || calls != 2 || len(f.opened) != 2 || f.opened[0].closes != 0 {
			t.Fatal("replacement interrupted a borrower", err, calls, f.events)
		}
		return task.ErrUnknown
	})
	if err != task.ErrUnknown || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.service.observer == nil || f.service.observer.client != f.opened[1] {
		t.Fatal("late failure retired the wrong observer", err, f.events)
	}
	if err := f.service.release(ctx, f.opened[0]); err != nil || f.opened[0].closes != 1 {
		t.Fatal("retirement recreated a registration", err, f.events)
	}
}
