package profile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCloseFencesRoutesThenClientsThenJournalAndKeepsOneOutcome(t *testing.T) {
	f := newHandoffFixture(t)
	// The client of a task's effect and the observing one, over two routes.
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.handoff.Read(context.Background(), f.scope("other"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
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
		_, err := f.service.Close(ctx, CloseCommand{})
		done <- err
	}()
	<-entered
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if out, err := f.service.Close(cancelled, CloseCommand{}); out != nil || err != task.ErrUnknown {
		t.Fatal("unfinished cleanup was not unknown", out, err)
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
		if out, again := f.service.Close(cancelled, CloseCommand{}); out != nil || again != err {
			t.Fatal("retained cleanup replaced", out, again)
		}
	}
	if len(f.events) != 5 {
		t.Fatal("cleanup repeated", f.events)
	}
}

func TestCloseAnswersSuccessOnceAndRefusesAbsentLifetimes(t *testing.T) {
	f := newHandoffFixture(t)
	ctx := context.Background()
	f.open = func(c client.ProfileClient) (client.ProfileClient, error) { return c, nil }
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	var absent *Service
	for name, refused := range map[string]func() (*CloseResult, error){
		"absent":  func() (*CloseResult, error) { return absent.Close(ctx, CloseCommand{}) },
		"context": func() (*CloseResult, error) { return f.service.Close(nil, CloseCommand{}) },
		"unbuilt": func() (*CloseResult, error) { return (&Service{}).Close(ctx, CloseCommand{}) },
	} {
		if out, err := refused(); out != nil || err != task.ErrUnavailable {
			t.Fatal(name, out, err)
		}
	}
	for range 2 {
		if out, err := f.service.Close(ctx, CloseCommand{}); out == nil || err != nil {
			t.Fatal(out, err)
		}
	}
	if got := strings.Join(f.events, " "); got != "fence client journal" || !f.closed.Load() {
		t.Fatal(got)
	}
}

func TestRetireClosesOnlyAPresentLifetime(t *testing.T) {
	ctx := context.Background()
	if err := Retire(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := Retire(ctx, true, nil); err != task.ErrUnavailable {
		t.Fatal(err)
	}
	f := newFixture(t)
	if err := Retire(ctx, true, f.service); err != nil || strings.Join(f.events, " ") != "journal" {
		t.Fatal(err, f.events)
	}
}

func TestCloseWithPendingEffectDoesNotRepeatCleanupOrDispatch(t *testing.T) {
	f := newHandoffFixture(t)
	f.found = &repo.Operation{}
	entered, resume := make(chan struct{}), make(chan struct{})
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		close(entered)
		<-resume
		return task.Receipt{}, task.ErrUnknown
	}
	defer f.claim(t, "operation")()
	done := make(chan error, 1)
	go func() {
		receipt, err := f.handoff.Dispatch(context.Background(), f.scope("task"), capability.HandoffEffect{Action: task.Create, OperationID: "operation", TaskID: "task"})
		if receipt.State != task.Uncertain {
			t.Error("pending operation became known", receipt)
		}
		done <- err
	}()
	<-entered
	_, err := f.service.Close(context.Background(), CloseCommand{})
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
	if err := f.handoff.Read(context.Background(), f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 1 || f.routes[0].fenced.Load() != 1 {
		t.Fatal("close missed a client or a route")
	}
	if _, err := f.handoff.Hold(context.Background()); err != task.ErrUnavailable {
		t.Fatal("a closed lifetime lets a change in", err)
	}
	if handoff, err := NewHandoff(nil, nil); handoff != nil || err == nil {
		t.Fatal("handoff without a lifetime")
	}
}
