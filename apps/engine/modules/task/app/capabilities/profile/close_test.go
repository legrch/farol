package profile

import (
	"context"
	"errors"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCloseFencesRoutesThenClientsThenJournalAndKeepsOneOutcome(t *testing.T) {
	f := newHandoffFixture(t)
	// The client of a task's effect and the observing one, over two routes.
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.profile.Read(context.Background(), f.scope("other"), func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	clientErr, journalErr := errors.New("client unknown"), errors.New("journal unknown")
	f.opened[0].err, f.journalErr = clientErr, journalErr
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	f.onJournal = func() {
		if !f.gate.TryLock() {
			t.Error("cleanup held the lifetime gate")
		} else {
			f.gate.Unlock()
		}
		close(entered)
		<-release
	}
	done := make(chan error, 1)
	go func() {
		done <- f.profile.Close(ctx)
	}()
	<-entered
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.profile.Close(cancelled); err != domain.ErrUnknown {
		t.Fatal("unfinished cleanup was not unknown", err)
	}
	close(release)
	err := <-done
	if !errors.Is(err, clientErr) || !errors.Is(err, journalErr) {
		t.Fatal("a cleanup failure was dropped", err)
	}
	if got := strings.Join(f.events, " "); got != "fence fence client client journal" {
		t.Fatal("close order", got)
	}
	for range 20 {
		if again := f.profile.Close(cancelled); again != err {
			t.Fatal("retained cleanup replaced", again)
		}
	}
	if len(f.events) != 5 {
		t.Fatal("cleanup repeated", f.events)
	}
}

func TestCloseAnswersSuccessOnceAndRefusesAbsentLifetimes(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	f.open = func(c clientport.ProfileClient) (clientport.ProfileClient, error) { return c, nil }
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	var absent *Capability
	for name, refused := range map[string]func() error{
		"absent":  func() error { return absent.Close(ctx) },
		"context": func() error { return f.profile.Close(nil) },
		"unbuilt": func() error { return (&Capability{}).Close(ctx) },
	} {
		if err := refused(); err != domain.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
	for range 2 {
		if err := f.profile.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(f.events, " "); got != "fence client journal" || !f.closed.Load() {
		t.Fatal(got)
	}
}

func TestCloseOfAnUnusedLifetimeClosesOnlyItsJournal(t *testing.T) {
	f := newFixture(t)
	if err := f.profile.Close(context.Background()); err != nil || strings.Join(f.events, " ") != "journal" {
		t.Fatal(err, f.events)
	}
}

func TestCloseWithPendingEffectDoesNotRepeatCleanupOrDispatch(t *testing.T) {
	f := newHandoffFixture(t)
	f.found = &repoport.OperationRecord{}
	entered, resume := make(chan struct{}), make(chan struct{})
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		close(entered)
		<-resume
		return task.Receipt{}, domain.ErrUnknown
	}
	defer f.claim(t, "operation")()
	done := make(chan error, 1)
	go func() {
		receipt, err := f.profile.Dispatch(context.Background(), capabilityport.DispatchParams{
			Scope: f.scope("task"),
			Effect: capabilityport.HandoffEffect{
				Action:      task.Create,
				OperationID: "operation",
				TaskID:      "task",
			},
		})
		if receipt.State != task.Uncertain {
			t.Error("pending operation became known", receipt)
		}
		done <- err
	}()
	<-entered
	err := f.profile.Close(context.Background())
	close(resume)
	if dispatch := <-done; err != nil || dispatch != nil || len(f.opened) != 1 || f.opened[0].closes != 1 || f.routes[0].fenced.Load() != 1 {
		t.Fatal(err, dispatch, f.events)
	}
}

func TestCloseRetiresTheClientsOfAHandoff(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.profile.Read(context.Background(), f.scope("task"), func(context.Context, capabilityport.HandoffTurn, capabilityport.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := f.profile.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 1 || f.routes[0].fenced.Load() != 1 {
		t.Fatal("close missed a client or a route")
	}
	if _, err := f.profile.Hold(context.Background()); err != domain.ErrUnavailable {
		t.Fatal("a closed lifetime lets a change in", err)
	}
}
