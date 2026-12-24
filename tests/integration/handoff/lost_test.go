//go:build darwin || linux

package handoff_test

import (
	"context"
	"maps"
	"testing"
	"time"

	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/modules/task/infra/intent"
)

// sentAs is the comparison the journal's owner makes: the digest of the send,
// computed again over the same intention for a text Codex shows.
func sentAs(d clientport.Dispatch) func(string) bool {
	stored := d.Intent
	stored.Digest = ""
	digest := intent.Fingerprint(stored, d.Message, "")
	return func(text string) bool { return intent.Fingerprint(stored, text, "") == digest }
}

func found(client *codex.Client, f *fixture, known task.Reference, d clientport.Dispatch) clientport.NewTurn {
	return client.NewTurn(context.Background(), f.selection.Binding, known, sentAs(d))
}

var cannotTell = clientport.NewTurn{Answer: clientport.NewTurnUnknown}

func one(turn string) clientport.NewTurn {
	return clientport.NewTurn{Answer: clientport.OneNewTurn, TurnID: turn}
}

// lose sends a dispatch whose turn/start reply never arrives, and returns the
// thread it was sent to.
func lose(t *testing.T, client *codex.Client, f *fixture, d clientport.Dispatch) string {
	t.Helper()
	f.server.drop("turn/start")
	receipt, err := client.Dispatch(context.Background(), d, keep)
	if err != nil || receipt.State != task.Uncertain || receipt.Reference.ThreadID == "" {
		t.Fatal(receipt, err)
	}
	stop(t, client)
	return receipt.Reference.ThreadID
}

// hang sends a dispatch whose turn/start the server has accepted and not yet
// run, and loses the connection. run lets the server apply it afterwards.
func hang(t *testing.T, client *codex.Client, f *fixture, d clientport.Dispatch) (thread string, run func()) {
	t.Helper()
	arrived, run := f.server.delay("turn/start")
	answer := make(chan task.Receipt, 1)
	go func() {
		receipt, _ := client.Dispatch(context.Background(), d, keep)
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
	stop(t, client)
	return receipt.Reference.ThreadID, run
}

func TestLostCreateTurnIsFoundByItsMessage(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	d := f.dispatch(task.Create, "create-1", "goal", task.Reference{})
	thread := lose(t, first, f, d)
	second, _ := f.client(t)
	turns := f.server.turns(thread)
	if len(turns) != 1 {
		t.Fatal(turns)
	}
	if got := found(second, f, task.Reference{ThreadID: thread}, d); got != one(turns[0].id) {
		t.Fatal(got)
	}
	if got, want := f.server.mutations(), (map[string]int{"thread/start": 1, "turn/start": 1}); !maps.Equal(got, want) {
		t.Fatal("the read sent something", got)
	}
}

func TestLostContinueTurnIsFoundAfterItsParent(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	ref := create(t, first, f)
	f.server.finish(t, ref.ThreadID, "first answer")
	d := f.dispatch(task.Continue, "continue-1", "next", ref)
	lose(t, first, f, d)
	second, _ := f.client(t)
	turns := f.server.turns(ref.ThreadID)
	if len(turns) != 2 {
		t.Fatal(turns)
	}
	if got := found(second, f, ref, d); got != one(turns[1].id) {
		t.Fatal(got)
	}
}

// An accepted start may run after its sender is gone, so a thread without a new
// turn never proves that there will be none.
func TestLateStartIsUnknownUntilItRuns(t *testing.T) {
	f := newFixture(t)
	first, _ := f.client(t)
	d := f.dispatch(task.Create, "create-1", "goal", task.Reference{})
	thread, run := hang(t, first, f, d)
	second, _ := f.client(t)
	known := task.Reference{ThreadID: thread}
	if turns := f.server.turns(thread); len(turns) != 0 {
		t.Fatal(turns)
	}
	if got := found(second, f, known, d); got != cannotTell {
		t.Fatal("an empty thread answered", got)
	}
	run()
	turns := f.server.turns(thread)
	if len(turns) != 1 {
		t.Fatal(turns)
	}
	if got := found(second, f, known, d); got != one(turns[0].id) {
		t.Fatal(got)
	}
}

func TestTurnsTheOwnerStartedSettleNothing(t *testing.T) {
	t.Run("instead of the lost create", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		d := f.dispatch(task.Create, "create-1", "goal", task.Reference{})
		thread, _ := hang(t, first, f, d)
		f.server.startByHand(t, thread, "something else")
		second, _ := f.client(t)
		if got := found(second, f, task.Reference{ThreadID: thread}, d); got != cannotTell {
			t.Fatal(got)
		}
	})
	t.Run("instead of the lost continue", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		ref := create(t, first, f)
		f.server.finish(t, ref.ThreadID, "first answer")
		d := f.dispatch(task.Continue, "continue-1", "next", ref)
		hang(t, first, f, d)
		f.server.startByHand(t, ref.ThreadID, "something else")
		second, _ := f.client(t)
		if got := found(second, f, ref, d); got != cannotTell {
			t.Fatal(got)
		}
	})
	t.Run("after the lost turn", func(t *testing.T) {
		f := newFixture(t)
		first, _ := f.client(t)
		d := f.dispatch(task.Create, "create-1", "goal", task.Reference{})
		thread := lose(t, first, f, d)
		f.server.finish(t, thread, "done")
		// Two newer turns are never one, whatever they say.
		f.server.startByHand(t, thread, "goal")
		second, _ := f.client(t)
		if got := found(second, f, task.Reference{ThreadID: thread}, d); got != cannotTell {
			t.Fatal(got)
		}
	})
}
