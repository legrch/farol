package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func receipt(turn string) ConfirmCommand {
	item := "host-context-compaction-1"
	return ConfirmCommand{
		ThreadID: "thread-1", TurnID: turn, ModelID: "chatgpt-web/model-1", ItemID: &item, Signal: TurnCompleted,
	}
}

func (w *world) confirm(c *Continuity, cmd ConfirmCommand, want Code) {
	w.t.Helper()
	result, err := c.Confirm(bg, cmd)
	if want != "" {
		refused(w.t, err, want)
		return
	}
	if err != nil {
		w.t.Fatal(err)
	}
	if result.Session.Phase != session.Active || result.Session.Epoch != 2 {
		w.t.Error(result.Session.Phase, result.Session.Epoch)
	}
}

func TestConfirm(t *testing.T) {
	cases := map[string]func(*testing.T, *world){
		"uses an exact host item and turn receipt when the next request hides the checkpoint": func(t *testing.T, w *world) {
			result := w.replaces(w.start(), "turn-1")
			restarted := w.start()
			w.confirm(restarted, receipt("turn-other"), ReconciliationFailed)
			w.confirm(restarted, receipt("turn-1"), "")
			// Repeated, it finds the compaction finished.
			w.confirm(restarted, receipt("turn-1"), "")
			if again := w.replaces(restarted, "turn-1"); *again != *result {
				t.Error(again)
			}
			if w.engine.count("select") != 1 || w.engine.count("request") != 1 || w.engine.count("retire") != 1 || w.originals() != 0 {
				t.Error(w.engine.effects)
			}
		},
		"retries only local source cleanup after an exact host confirmation": func(t *testing.T, w *world) {
			w.engine.retiring = []session.Receipt{{Outcome: session.ReceiptUnknown, Code: "SOURCE_RETIREMENT_UNKNOWN"}}
			c := w.start()
			w.replaces(c, "turn-1")
			w.confirm(c, receipt("turn-1"), ReconciliationFailed)
			w.phase(session.OutcomeUnknown, 1)
			w.confirm(c, receipt("turn-1"), "")
			if w.engine.count("request") != 1 || w.engine.count("observe") != 0 || w.engine.count("retire") != 2 {
				t.Error(w.engine.effects)
			}
		},
		"A10 keeps a superseded retirement blocked and resumable, then finishes it without a second summary": func(t *testing.T, w *world) {
			superseded := session.Receipt{Outcome: session.ReceiptBlocked, Code: "SOURCE_RETIREMENT_SUPERSEDED"}
			w.engine.retiring = []session.Receipt{superseded, superseded}
			c := w.start()
			w.replaces(c, "turn-1")
			for range 2 {
				w.confirm(c, receipt("turn-1"), ReconciliationFailed)
				w.phase(session.Blocked, 1)
				if w.current().Operation.CheckpointID == nil || *w.current().BlockedCode != "SOURCE_RETIREMENT_SUPERSEDED" {
					t.Error(w.current())
				}
			}
			w.confirm(c, receipt("turn-1"), "")
			if w.engine.count("request") != 1 || w.engine.count("retire") != 3 {
				t.Error(w.engine.effects)
			}
		},
		"refuses a confirmation that does not name the compaction": func(t *testing.T, w *world) {
			c := w.start()
			w.confirm(c, receipt("turn-1"), ReconciliationFailed)
			w.replaces(c, "turn-1")
			empty := ""
			for _, change := range []func(*ConfirmCommand){
				func(r *ConfirmCommand) { r.ThreadID = "" },
				func(r *ConfirmCommand) { r.ModelID = "" },
				func(r *ConfirmCommand) { r.TurnID = "" },
				func(r *ConfirmCommand) { r.ItemID = nil },
				func(r *ConfirmCommand) { r.ItemID = &empty },
				func(r *ConfirmCommand) { r.Signal = "other" },
				func(r *ConfirmCommand) { r.ModelID = "other/model-2" },
			} {
				cmd := receipt("turn-1")
				change(&cmd)
				w.confirm(c, cmd, ReconciliationFailed)
			}
			for _, call := range []string{"load", "checkpoint", "save", "deleteSource"} {
				w.store.fail = call
				w.confirm(c, receipt("turn-1"), ReconciliationFailed)
			}
			w.store.fail = "deleteSource"
			w.confirm(c, receipt("turn-1"), ReconciliationFailed)
			w.store.fail = ""
			bare := receipt("turn-1")
			bare.ItemID, bare.Signal = nil, ThreadCompacted
			w.confirm(c, bare, "")
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, build(t)) })
	}
}
