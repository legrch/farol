//go:build darwin || linux

package handoff_test

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

// handed is a dispatch of a handed off task: an admission and no Chat parent.
func handed(d clientport.Dispatch) clientport.Dispatch {
	d.Intent.Parent = task.Parent{}
	d.Intent.Admission = task.AdmissionBinding{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        d.Intent.TaskID,
		TaskEpoch:     2,
		ParticipantID: "participant",
		TurnID:        "turn-2",
	}
	return d
}

// newTurn is the turn the client finds for a lost send, or none when it read the
// thread and there is no such turn.
func newTurn(t *testing.T, driver *codexclient.Client, f *fixture, known task.Reference, d clientport.Dispatch) string {
	t.Helper()
	match, err := driver.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
		Binding:   f.selection.Binding,
		Known:     known,
		MessageID: d.Intent.OperationID,
	})
	found := match != nil
	var turnID string
	if found {
		turnID = *match
	}
	if err != nil || found != (turnID != "") {
		t.Fatal(turnID, found, err)
	}
	return turnID
}

// lose sends a dispatch whose turn/start reply never arrives, and returns the
// thread it was sent to.
func lose(t *testing.T, driver *codexclient.Client, f *fixture, d clientport.Dispatch) string {
	t.Helper()
	f.server.drop("turn/start")
	receipt, err := driver.Dispatch(context.Background(), d, keep)
	if err != nil || receipt.State != task.Uncertain || receipt.Reference.ThreadID == "" {
		t.Fatal(receipt, err)
	}
	stop(t, driver)
	return receipt.Reference.ThreadID
}

// hang sends a dispatch whose turn/start the server has accepted and not yet
// run, and loses the connection. run lets the server apply it afterwards.
func hang(t *testing.T, driver *codexclient.Client, f *fixture, d clientport.Dispatch) (thread string, run func()) {
	t.Helper()
	arrived, run := f.server.delay("turn/start")
	answer := make(chan task.Receipt, 1)
	go func() {
		receipt, _ := driver.Dispatch(context.Background(), d, keep)
		answer <- receipt
	}()
	select {
	case <-arrived:
	case <-time.After(lease):
		t.Fatal("the turn was never asked for")
	}
	f.server.disconnect()
	receipt := <-answer
	if receipt.State != task.Uncertain || receipt.Reference.ThreadID == "" {
		t.Fatal(receipt)
	}
	stop(t, driver)
	return receipt.Reference.ThreadID, run
}

func TestLostCreateTurnIsFoundByItsMessageID(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	d := handed(f.dispatch(task.Create, "create-1", "goal", task.Reference{}))
	thread := lose(t, first, f, d)
	second, _ := f.client(t)
	turns := f.server.turns(thread)
	if len(turns) != 1 {
		t.Fatal(turns)
	}
	if got := newTurn(t, second, f, task.Reference{ThreadID: thread}, d); got != turns[0].id {
		t.Fatal(got)
	}
	if got, want := f.server.mutations(), (map[string]int{
		"thread/start": 1,
		"turn/start":   1,
	}); !maps.Equal(got, want) {
		t.Fatal("the read sent something", got)
	}
}

func TestLostContinueTurnIsFoundAfterItsParent(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	ref := create(t, first, f)
	f.server.finish(t, ref.ThreadID, "first answer")
	d := handed(f.dispatch(task.Continue, "continue-1", "next", ref))
	lose(t, first, f, d)
	second, _ := f.client(t)
	turns := f.server.turns(ref.ThreadID)
	if len(turns) != 2 {
		t.Fatal(turns)
	}
	if got := newTurn(t, second, f, ref, d); got != turns[1].id {
		t.Fatal(got)
	}
}

// An accepted start may run after its sender is gone, so a thread without a new
// turn never proves that there will be none.
func TestLateStartIsUnknownUntilItRuns(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	d := handed(f.dispatch(task.Create, "create-1", "goal", task.Reference{}))
	thread, run := hang(t, first, f, d)
	second, _ := f.client(t)
	known := task.Reference{ThreadID: thread}
	if turns := f.server.turns(thread); len(turns) != 0 {
		t.Fatal(turns)
	}
	if got := newTurn(t, second, f, known, d); got != "" {
		t.Fatal("an empty thread answered", got)
	}
	run()
	turns := f.server.turns(thread)
	if len(turns) != 1 {
		t.Fatal(turns)
	}
	if got := newTurn(t, second, f, known, d); got != turns[0].id {
		t.Fatal(got)
	}
}

func TestLookupThatLosesTheHostIsAnError(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	d := handed(f.dispatch(task.Create, "create-1", "goal", task.Reference{}))
	thread := lose(t, first, f, d)
	second, _ := f.client(t)
	f.server.drop("thread/turns/list")
	match, err := second.FindNewTurn(context.Background(), clientport.FindNewTurnParams{
		Binding:   f.selection.Binding,
		Known:     task.Reference{ThreadID: thread},
		MessageID: d.Intent.OperationID,
	})
	found := match != nil
	var turnID string
	if found {
		turnID = *match
	}
	if turnID != "" || found || !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(turnID, found, err)
	}
}

func TestTurnsTheOwnerStartedSettleNothing(t *testing.T) {
	t.Run("instead of the lost create", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		d := handed(f.dispatch(task.Create, "create-1", "goal", task.Reference{}))
		thread, _ := hang(t, first, f, d)
		// The same words are not the same send.
		f.server.startByHand(t, thread, "goal")
		second, _ := f.client(t)
		if got := newTurn(t, second, f, task.Reference{ThreadID: thread}, d); got != "" {
			t.Fatal(got)
		}
	})
	t.Run("instead of the lost continue", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		ref := create(t, first, f)
		f.server.finish(t, ref.ThreadID, "first answer")
		d := handed(f.dispatch(task.Continue, "continue-1", "next", ref))
		hang(t, first, f, d)
		f.server.startByHand(t, ref.ThreadID, "next")
		second, _ := f.client(t)
		if got := newTurn(t, second, f, ref, d); got != "" {
			t.Fatal(got)
		}
	})
	t.Run("after the lost turn", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		d := handed(f.dispatch(task.Create, "create-1", "goal", task.Reference{}))
		thread := lose(t, first, f, d)
		f.server.finish(t, thread, "done")
		// Two newer turns are never one, whatever they say.
		f.server.startByHand(t, thread, "goal")
		second, _ := f.client(t)
		if got := newTurn(t, second, f, task.Reference{ThreadID: thread}, d); got != "" {
			t.Fatal(got)
		}
	})
}
