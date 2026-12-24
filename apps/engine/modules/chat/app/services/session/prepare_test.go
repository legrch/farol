package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// carrying is a turn whose input holds the marker of a checkpoint.
func carrying(turn string, checkpoint session.Envelope) PrepareCommand {
	return PrepareCommand{
		ThreadID: "thread-1", TurnID: turn, ModelID: "chatgpt-web/model-1",
		Replay: session.Replay{Origin: session.ReplacementHistory, Checkpoint: checkpoint},
	}
}

func markerless(turn string) PrepareCommand {
	return PrepareCommand{
		ThreadID: "thread-1", TurnID: turn, ModelID: "chatgpt-web/model-1",
		Replay: session.Replay{Code: string(CheckpointNotFound)},
	}
}

// confirmed compacts once and has the host confirm it.
func (w *world) confirmed(c *Continuity) {
	w.t.Helper()
	w.replaces(c, "turn-1")
	if _, err := c.Confirm(bg, receipt("turn-1")); err != nil {
		w.t.Fatal(err)
	}
	w.phase(session.Active, 2)
}

func (w *world) prepares(c *Continuity, cmd PrepareCommand, sent bool) *PrepareResult {
	w.t.Helper()
	result, err := c.Prepare(bg, cmd)
	if err != nil {
		w.t.Fatal(err)
	}
	if (result.Context != nil) != sent {
		w.t.Errorf("context %v want %v", result.Context != nil, sent)
	}
	return result
}

func TestPrepare(t *testing.T) {
	cases := map[string]func(*testing.T, *world){
		"never rebinds a saved checkpoint to another model": func(t *testing.T, w *world) {
			w.replaces(w.start(), "turn-1")
			before := w.current()
			other := carrying("turn-2", w.checkpoint())
			other.ModelID = "other/model-2"
			_, err := w.start().Prepare(bg, other)
			refused(t, err, ForeignBinding)
			if w.current().Phase != before.Phase || w.engine.count("retire") != 0 {
				t.Error(w.current().Phase)
			}
		},
		"rejects a valid transport envelope whose content differs from the durable checkpoint": func(t *testing.T, w *world) {
			c := w.start()
			w.replaces(c, "turn-1")
			forged := w.checkpoint()
			forged.Content.Goal = "forged"
			_, err := c.Prepare(bg, carrying("turn-2", forged))
			refused(t, err, CheckpointInvalid)
			// Nor one in another shape than the source was kept in.
			other := carrying("turn-2", w.checkpoint())
			other.Replay.Origin = session.CompactionItem
			_, err = c.Prepare(bg, other)
			refused(t, err, CheckpointInvalid)
			w.phase(session.HandoffOffered, 1)
		},
		"lets a thread go on as it stood while the host has not taken the offer": func(t *testing.T, w *world) {
			c := w.start()
			w.replaces(c, "turn-1")
			// No marker: the turn carries what the previous epoch left, here
			// nothing, and the offer stays open for a host that did take it.
			if got := w.prepares(c, markerless("turn-2"), false); got.CheckpointID != "" {
				t.Error(got.CheckpointID)
			}
			w.phase(session.HandoffOffered, 1)
			w.prepares(c, carrying("turn-3", w.checkpoint()), true)
			w.phase(session.Active, 2)
		},
		"refuses a turn at once while another call about its thread runs": func(t *testing.T, w *world) {
			c := w.start()
			cmd := markerless("turn-1")
			end, ok := c.idle(cmd.ThreadID)
			if !ok {
				t.Fatal("nothing runs yet")
			}
			_, err := c.Prepare(bg, cmd)
			refused(t, err, ReconciliationFailed)
			end()
			w.prepares(c, cmd, false)
		},
		"admits a thread with no compaction under first-turn rules": func(t *testing.T, w *world) {
			c := w.start()
			w.prepares(c, markerless("turn-1"), false)
			w.store.sessions[thread] = session.New(thread)
			if got := w.prepares(c, markerless("turn-1"), false); got.CheckpointID != "" {
				t.Error(got.CheckpointID)
			}
		},
		"HR-009/F1 restores the epoch's exact checkpoint into a markerless turn after an exact host confirmation, across restarts, once per delivery": func(t *testing.T, w *world) {
			first := w.start()
			w.confirmed(first)
			prepared := w.prepares(first, markerless("turn-after-1"), true)
			if _, err := first.Deliver(bg, DeliverCommand{prepared.CheckpointID}); err != nil {
				t.Fatal(err)
			}
			if got := w.prepares(first, markerless("turn-after-2"), false); got.CheckpointID != prepared.CheckpointID {
				t.Error(got.CheckpointID)
			}
			// Delivery is remembered by one process only.
			w.prepares(w.start(), markerless("turn-after-3"), true)
		},
		"HR-009/F1-03 keeps the checkpoint undelivered after a marker-carrying turn was refused before submission, and restores it to a later markerless turn": func(t *testing.T, w *world) {
			c := w.start()
			w.replaces(c, "turn-1")
			stored := w.checkpoint()
			w.prepares(c, carrying("turn-2", stored), true)
			w.phase(session.Active, 2)
			w.prepares(c, markerless("turn-later"), true)
			// A later turn of the epoch still carries the marker.
			w.prepares(c, carrying("turn-3", stored), true)
			if w.engine.count("request") != 1 || w.engine.count("retire") != 1 {
				t.Error(w.engine.effects)
			}
		},
		"HR-009/F1-06 refuses a markerless turn whose active epoch names a missing or inconsistent checkpoint instead of falling back to a fresh session": func(t *testing.T, w *world) {
			c := w.start()
			w.confirmed(c)
			stored := w.checkpoint()
			key := "thread-1/" + stored.CheckpointID
			delete(w.store.checkpoints, key)
			_, err := c.Prepare(bg, markerless("turn-missing"))
			refused(t, err, CheckpointInvalid)
			for _, change := range []func(*session.Envelope){
				func(e *session.Envelope) { e.Epoch = 7 },
				func(e *session.Envelope) { e.OperationID = "other" },
				func(e *session.Envelope) { e.SourceBoundary = "other" },
			} {
				changed := stored
				change(&changed)
				w.store.checkpoints[key] = changed
				_, err := c.Prepare(bg, markerless("turn-inconsistent"))
				refused(t, err, CheckpointInvalid)
			}
			w.store.checkpoints[key] = stored
			w.prepares(c, markerless("turn-ok"), true)
		},
		"never renders the checkpoint of a thread that is not a live task, even when its store survived a failed close": func(t *testing.T, w *world) {
			live := true
			w.live = func(string) bool { return live }
			c := w.start()
			w.confirmed(c)
			stored := w.checkpoint()
			w.prepares(c, markerless("turn-live"), true)
			live = false
			w.store.calls = nil
			w.prepares(c, markerless("turn-after-close"), false)
			_, err := c.Prepare(bg, carrying("turn-after-close", stored))
			refused(t, err, CheckpointInvalid)
			opaque := markerless("turn-opaque")
			opaque.Replay.Code = "HOST_COMPACTION_OPAQUE"
			_, err = c.Prepare(bg, opaque)
			refused(t, err, Code("HOST_COMPACTION_OPAQUE"))
			if len(w.store.calls) != 0 {
				t.Error(w.store.calls)
			}
		},
		"rejects opaque host context before an ordinary provider turn": func(t *testing.T, w *world) {
			opaque := markerless("turn-1")
			opaque.Replay.Code = "HOST_COMPACTION_OPAQUE"
			_, err := w.start().Prepare(bg, opaque)
			refused(t, err, Code("HOST_COMPACTION_OPAQUE"))
			opaque.TurnID = ""
			_, err = w.start().Prepare(bg, opaque)
			refused(t, err, RequestInvalid)
		},
		"fails closed when the reconciliation cannot read or keep": func(t *testing.T, w *world) {
			c := w.start()
			w.replaces(c, "turn-1")
			stored := w.checkpoint()
			for _, call := range []string{"load", "checkpoint", "source", "save", "deleteSource"} {
				w.store.fail = call
				_, err := c.Prepare(bg, carrying("turn-2", stored))
				refused(t, err, ReconciliationFailed)
			}
			w.store.fail = ""
			w.prepares(c, carrying("turn-2", stored), true)
			for _, call := range []string{"load", "checkpoint"} {
				w.store.fail = call
				_, err := c.Prepare(bg, markerless("turn-3"))
				refused(t, err, ReconciliationFailed)
			}
		},
		"resumes an exact marker in a new process after any step past the offer": func(t *testing.T, _ *world) {
			confirmed := func(s session.Session) session.Session { return step(t)(s.ConfirmHostContext("host-kept")) }
			for name, c := range map[string]struct {
				left    func(session.Session) session.Session
				retires int
			}{
				"confirmed": {confirmed, 2},
				"retired": {func(s session.Session) session.Session {
					return step(t)(confirmed(s).MarkOldEpochRetired())
				}, 0},
				"retirement unknown": {func(s session.Session) session.Session {
					return step(t)(confirmed(s).MarkOutcomeUnknown("SOURCE_RETIREMENT_UNKNOWN"))
				}, 1},
				"retirement blocked": {func(s session.Session) session.Session {
					return step(t)(confirmed(s).BlockContext("CONTEXT_RETIREMENT_STORE_FAILED"))
				}, 1},
			} {
				w := build(t)
				w.replaces(w.start(), "turn-1")
				stored := w.checkpoint()
				w.store.sessions[thread] = c.left(w.current())
				restarted := w.start()

				// The source is checked as before, and a failure records no
				// confirmation of its own.
				other := carrying("turn-2", stored)
				other.Replay.Origin = session.CompactionItem
				_, err := restarted.Prepare(bg, other)
				refused(t, err, CheckpointInvalid)
				w.store.fail = "save"
				_, err = restarted.Prepare(bg, carrying("turn-2", stored))
				refused(t, err, ReconciliationFailed)
				w.store.fail = ""
				if len(restarted.confirmations) != 0 {
					t.Error(name, restarted.confirmations)
				}

				w.prepares(restarted, carrying("turn-3", stored), true)
				w.phase(session.Active, 2)
				if w.engine.count("request") != 1 || w.engine.count("retire") != c.retires {
					t.Error(name, w.engine.effects)
				}
			}
			// A stop that retiring again cannot clear stays refused.
			w := build(t)
			w.replaces(w.start(), "turn-1")
			stored := w.checkpoint()
			w.store.sessions[thread] = step(t)(confirmed(w.current()).BlockContext("SOURCE_RETIREMENT_BLOCKED"))
			_, err := w.start().Prepare(bg, carrying("turn-2", stored))
			refused(t, err, CheckpointInvalid)
		},
		"answers a classified session by its code": func(t *testing.T, w *world) {
			c := w.start()
			w.engine.summary = []session.SummaryReceipt{{Outcome: session.ReceiptBlocked, Code: "GONE"}}
			_, err := c.Replace(bg, compaction("turn-1"))
			refused(t, err, SummaryBlocked)
			_, err = c.Prepare(bg, markerless("turn-2"))
			refused(t, err, SummaryBlocked)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, build(t)) })
	}
}
