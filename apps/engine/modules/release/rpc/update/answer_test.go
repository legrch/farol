package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	"github.com/legrch/farol/pkg/envelope"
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
		id := envelope.Decimal(envelope.Uint(value(publication.Effect)) + 1)
		is(t, f.call("release.update.answer", map[string]any{"effect": id, "kind": "discover", "body": offering}), "refused", "update_effect_not_outstanding")
		is(t, f.reply(publication, doneBody), "ok", "")
		f.answer(rules.Discover, offering)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
	})
}
