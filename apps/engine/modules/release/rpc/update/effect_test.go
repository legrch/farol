package update

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func next(after time.Duration) map[string]any {
	return map[string]any{"deadlineMillis": within(after)}
}

// next is sent beside open, which runs on a goroutine of its own, so it may come
// first.
func TestNextWaitsForOpen(t *testing.T) {
	bubble(t, func(f *fixture) {
		early := f.start("release.update.next", next(10*time.Second))
		running(t, early)
		open := f.start("release.update.open", deadlined(map[string]any{"ports": ported()}))
		first := decode[wire.ReleaseUpdateNextResult](t, result(t, early)).Effect
		if first == nil || first.Kind != string(rules.RecoverRetained) {
			t.Fatalf("took %+v", first)
		}
		is(t, f.reply(*first, nothing), "ok", "")
		decode[wire.ReleaseUpdateState](t, result(t, open))
	})
}

func TestNextWithNothingEndsAtItsDeadline(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		started := time.Now()
		waiting := f.start("release.update.next", next(10*time.Second))
		running(t, waiting)
		outcome := <-waiting
		is(t, outcome, "ok", "")
		if string(outcome.Data) != `{}` || time.Since(started) != 10*time.Second {
			t.Fatalf("%s after %s", outcome.Data, time.Since(started))
		}
	})
}

func TestOneConsumerTakesEachEffectOnce(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		first := f.start("release.update.next", next(10*time.Second))
		is(t, f.call("release.update.next", next(10*time.Second)), "refused", "update_consumer_occupied")
		check := f.command("check")
		publication := decode[map[string]map[string]any](t, result(t, first))["effect"]
		if publication["kind"] != "publish" {
			t.Fatalf("took %v", publication)
		}
		// Nothing more is handed out while the publication is unanswered, and the
		// publication never again.
		if again := f.poll(); again != nil {
			t.Fatalf("handed out again: %+v", again)
		}
		is(t, f.call("release.update.answer", map[string]any{"effect": publication["effect"], "kind": "publish", "body": doneBody}), "ok", "")
		discover := f.take(rules.Discover)
		if again := f.poll(); again != nil {
			t.Fatalf("handed out again: %+v", again)
		}
		is(t, f.reply(discover, offering), "ok", "")
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
	})
}

// A consumer that gives up takes nothing: the next one gets the effect.
func TestAConsumerThatGaveUpTookNothing(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		is(t, <-f.start("release.update.next", next(time.Second)), "ok", "")
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Discover, offering)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
		synctest.Wait()
	})
}

// A lane effect, a preference write and an acknowledgement can be out at once,
// and each is answered on its own, in any order.
func TestThreeEffectsCanBeOutAtOnce(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeOnQuit", "notice", "noticeSeen"))
		check := f.command("check")
		f.perform(check, map[string]map[string]any{
			"discover": offering, "notice": {"result": "notice", "notice": map[string]any{"key": "offer", "seen": false}},
		})
		seen := f.start("release.update.acknowledge", deadlined(map[string]any{"key": "offer"}))
		mark := f.take(rules.MarkSeen)
		written := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		write := f.take(rules.WriteQuitPreference)
		download := f.command("download")
		f.answer(rules.Publish, doneBody)
		transfer := f.take(rules.Transfer)
		is(t, f.reply(write, map[string]any{"result": "confirmed", "enabled": true, "scope": "install-on-normal-quit"}), "ok", "")
		is(t, f.reply(transfer, lostBody), "ok", "")
		is(t, f.reply(mark, doneBody), "ok", "")
		for _, pending := range []<-chan envelope.Outcome{written, download, seen} {
			f.perform(pending, map[string]map[string]any{"notice": {"result": "lost"}})
		}
		if state := f.state(); state.Pending != 0 {
			t.Fatalf("%+v", state)
		}
	})
}

// An effect whose reply did not reach the desktop is never handed out again, so
// the channel is over.
func TestAnUndeliveredEffectEndsTheChannel(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.command("check")
		reply := f.methods["release.update.next"].AfterReply
		poll := func() envelope.Request {
			request := f.request("release.update.next", map[string]any{"deadlineMillis": within(time.Millisecond)})
			f.serve("release.update.next", request)
			return request
		}
		request := f.request("release.update.next", map[string]any{"deadlineMillis": within(time.Millisecond)})
		publication := decode[wire.ReleaseUpdateNextResult](t, f.serve("release.update.next", request)).Effect
		reply(request, true)
		if publication == nil || f.state().Lost {
			t.Fatal("a delivered effect ended the channel")
		}
		// The publication is unanswered, so this poll takes nothing.
		if empty := poll(); f.state().Lost {
			t.Fatal("a poll ended the channel")
		} else if reply(empty, true); f.state().Lost {
			t.Fatal("a delivered reply ended the channel")
		}
		is(t, f.reply(*publication, doneBody), "ok", "")
		synctest.Wait()
		reply(poll(), false)
		is(t, result(t, check), "ok", "")
		f.lostChannel()
	})
}

// oversized hands out an effect that the wire does not take.
type oversized struct{ *Server }

func (oversized) Next(context.Context, *releasev1.UpdateNext) (*releasev1.UpdateTaken, error) {
	return &releasev1.UpdateTaken{Effect: outgoing(rules.Effect{ID: 7, Kind: rules.MarkSeen, Key: strings.Repeat("k", 769)})}, nil
}

// An effect that does not fit the wire was taken from the queue and reaches
// nobody, so the channel is over.
func TestAnEffectThatCannotBeSentEndsTheChannel(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		methods := methodsOf(t, oversized{New(f.lifetime)}, func() { _, _ = f.lifetime.Lose(t.Context(), owner.LoseCommand{}) })
		outcome, err := methods["release.update.next"].Handle(t.Context(), f.request("release.update.next", next(time.Second)))
		if err != nil {
			t.Fatal(err)
		}
		is(t, *outcome, "unavailable", "update_unavailable")
		if !f.state().Lost {
			t.Fatal("the channel goes on")
		}
	})
}

// What the updater refuses took no effect, so the channel goes on.
func TestARefusedNextKeepsTheChannel(t *testing.T) {
	failed := unsent(func() { t.Error("the channel was lost") })
	for err, status := range map[error]string{
		errRequest: "refused", owner.ErrNotOpen: "refused", owner.ErrOccupied: "refused", owner.ErrClosed: "unavailable",
		context.Canceled: "unknown",
	} {
		if out, unknown := failed(err); unknown != nil || out.Status != status {
			t.Error(err, out, unknown)
		}
	}
}

func TestAnEffectIsSpelledWithItsArgumentsOnly(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.command("check")
		published := f.call("release.update.next", next(time.Second))
		if string(published.Data) != `{"effect":{"effect":"2","kind":"publish","view":{"phase":"checking"}}}` {
			t.Fatal(string(published.Data))
		}
		f.hangUp()
		gone(t, check)
	})
}
