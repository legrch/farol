package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func TestAnAnswerThatDoesNotFitChangesNothing(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		download := f.command("download")
		f.answer(rules.Publish, doneBody)
		transfer := f.take(rules.Transfer)
		before := f.state()
		send := func(effect, kind string, body map[string]any, code string) {
			t.Helper()
			is(t, f.call("release.update.answer", map[string]any{"effect": effect, "kind": kind, "body": body}), "refused", code)
		}
		id := value(transfer.Effect)
		send("1", "download", staged, "update_effect_not_outstanding")
		send("0", "download", staged, "update_effect_not_outstanding")
		// Another kind than the one taken, even with a body of that kind.
		send(id, "recover", nothing, "update_answer_mismatched")
		send(id, "publish", doneBody, "update_answer_mismatched")
		// Another kind, even with a body the taken kind admits.
		send(id, "prepareLocal", staged, "update_answer_mismatched")
		send(id, "recover", lostBody, "update_answer_mismatched")
		// A body of another kind under the kind taken.
		send(id, "download", nothing, "update_answer_mismatched")
		send(id, "download", doneBody, "update_answer_mismatched")
		send(id, "download", map[string]any{"result": "expired"}, "update_answer_mismatched")
		if after := f.state(); after.Pending != before.Pending || after.View.Phase != "downloading" {
			t.Fatalf("changed to %+v", after)
		}
		running(t, download)

		is(t, f.reply(transfer, staged), "ok", "")
		// A second answer, and progress of an answered download.
		send(id, "download", staged, "update_effect_not_outstanding")
		is(t, f.call("release.update.progress", map[string]any{"effect": id, "stage": "verifying"}), "refused", "update_effect_not_outstanding")
		f.answer(rules.Retain, doneBody)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, download), "ok", "")
	})
}

// An effect that was handed out to nobody cannot be answered.
func TestAnEffectNotTakenCannotBeAnswered(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.command("check")
		publication := f.take(rules.Publish)
		id := desktop.Decimal(desktop.Uint(value(publication.Effect)) + 1)
		is(t, f.call("release.update.answer", map[string]any{"effect": id, "kind": "discover", "body": offering}), "refused", "update_effect_not_outstanding")
		is(t, f.reply(publication, doneBody), "ok", "")
		f.answer(rules.Discover, offering)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
	})
}

// Progress needs no consumer and never waits: the rules limit how often a value
// is published, and status shows the newest one they published.
func TestProgressIsAdmittedWithoutAConsumer(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		transfer, download := f.downloading()
		report := func(stage string, counts ...string) wire.ReleaseUpdateProgress {
			out := wire.ReleaseUpdateProgress{Effect: value(transfer.Effect), Stage: stage}
			if len(counts) > 0 {
				out.ReceivedBytes, out.TotalBytes = &counts[0], &counts[1]
			}
			return out
		}
		received := func() string {
			t.Helper()
			progress := f.state().View.Progress
			if progress == nil {
				t.Fatal("no progress")
			}
			return value(progress.ReceivedBytes)
		}
		// Ticks within one quarter second are not published.
		for _, count := range []string{"1", "2", "3"} {
			is(t, f.call("release.update.progress", report("transferring", count, "1000")), "ok", "")
			f.clock.set(f.clock.now+1, true)
		}
		if received() != "1" {
			t.Fatal(received())
		}
		f.clock.set(f.clock.now+1_000, true)
		is(t, f.call("release.update.progress", report("transferring", "500", "1000")), "ok", "")
		if received() != "500" {
			t.Fatal(received())
		}
		for _, malformed := range []wire.ReleaseUpdateProgress{
			report("transferring"), report("verifying", "1", "2"), report("transferring", "1", "9007199254740992"),
			report("transferring", "9007199254740992", "9007199254740993"),
		} {
			is(t, f.call("release.update.progress", malformed), "refused", "invalid_ingress_request")
		}
		is(t, f.call("release.update.progress", report("verifying")), "ok", "")
		var last string
		for effect := f.poll(); effect != nil; effect = f.poll() {
			if effect.Effect != nil {
				t.Fatalf("a progress publication asks for an answer: %+v", effect)
			}
			last = effect.View.Progress.Stage
		}
		if last != "verifying" {
			t.Fatal(last)
		}
		is(t, f.reply(transfer, lostBody), "ok", "")
		f.answer(rules.Publish, doneBody)
		is(t, result(t, download), "ok", "")
		if view := f.state().View; view.Phase != "failed" || view.RecoveryRequired == nil || !*view.RecoveryRequired {
			t.Fatalf("a lost transfer: %+v", view)
		}
	})
}
