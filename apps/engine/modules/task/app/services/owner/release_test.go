package owner

import (
	"bytes"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestReleaseUsesNoGrantAndCannotOvertakeDispatch(t *testing.T) {
	for _, client := range []task.Client{task.ChatGPT, task.ClaudeLocal} {
		t.Run(string(client), func(t *testing.T) {
			e := start(t)
			e.Codex.Lost = "thread"
			out, err := e.slotFor(client).CreateHandoff(t.Context(), creating("op"))
			if err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal(out, err)
			}
			o := e.switchedOff().owner(&handofffixture.OwnerWay{E: e.Engine})
			rows, err := rowsOf(t.Context(), o)
			if err != nil || len(rows) != 1 || rows[0].Release.OperationID != "op" {
				t.Fatal(rows, err)
			}
			c := ReleaseHandoffCommand{Target: rows[0].Release}
			held, err := e.Served.Claim(capabilityport.ClaimParams{
				OperationID: "op",
				Caller:      owner,
			})
			if err != nil {
				t.Fatal(err)
			}
			if busy, err := rowsOf(t.Context(), o); err != nil || len(busy) != 1 || busy[0].Release != (task.Release{}) {
				t.Fatal("offered a release during dispatch", busy, err)
			}
			before := e.Bytes()
			if _, err := o.ReleaseHandoff(t.Context(), c); err != capabilityport.ErrHandoffHeld || !bytes.Equal(before, e.Bytes()) {
				t.Fatal(err)
			}
			held()
			got, err := o.ReleaseHandoff(t.Context(), c)
			if err != nil || got.ReleasedAt == 0 {
				t.Fatal(got, err)
			}
			before = e.Bytes()
			if again, err := o.ReleaseHandoff(t.Context(), c); err != nil || *again != *got || !bytes.Equal(before, e.Bytes()) || e.Codex.Sent() != 1 {
				t.Fatal(again, err)
			}
		})
	}
}

func TestLateProofEndsReleaseBeforeObservation(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		for _, release := range []bool{false, true} {
			t.Run(string(action)+map[bool]string{
				true:  "/released",
				false: "/offered",
			}[release], func(t *testing.T) {
				ctx := t.Context()
				e := start(t)
				id := e.TaskID("late")
				call := e.connector()
				if action == task.Continue {
					id = e.created("first")
					e.Codex.End("first", task.Completed, "")
					e.Codex.Lost = "turn"
					if out, err := call.ContinueHandoff(ctx, handoffsvc.ContinueHandoffCommand(following(id, "first", "late"))); err != nil || out.Receipt.State != task.Uncertain {
						t.Fatal(out, err)
					}
				} else {
					e.Codex.Lost = "turn"
					if out, err := call.CreateHandoff(ctx, creating("late")); err != nil || out.Receipt.State != task.Uncertain {
						t.Fatal(out, err)
					}
				}
				o := e.owner(&handofffixture.OwnerWay{E: e.Engine})
				rows, err := rowsOf(ctx, o)
				if err != nil || len(rows) != 1 || rows[0].Release.OperationID != "late" {
					t.Fatal(rows, err)
				}
				command := ReleaseHandoffCommand{Target: rows[0].Release}
				var recorded *ReleaseHandoffResult
				if release {
					if recorded, err = o.ReleaseHandoff(ctx, command); err != nil {
						t.Fatal(err)
					}
				}
				e.Codex.Lost, e.Codex.ObserveFails = "", true
				if s := e.status(id); s.Observed || s.Row.Pending != action {
					t.Fatal(s)
				}
				e = e.restart()
				op, err := e.Store.FindOperation(ctx, "late")
				if err != nil || op.Settled || op.Receipt.State != task.Uncertain || op.Lineage != (task.Reference{
					ThreadID: "thread-" + id,
					TurnID:   "turn-late",
				}) {
					t.Fatal(op, err)
				}
				o = e.owner(&handofffixture.OwnerWay{E: e.Engine})
				if rows, err := rowsOf(ctx, o); err != nil || len(rows) != 1 || rows[0].Release != (task.Release{}) || rows[0].ReleasedAt != 0 {
					t.Fatal(rows, err)
				}
				again, err := o.ReleaseHandoff(ctx, command)
				if release && (err != nil || *again != *recorded) || !release && err != domain.ErrConflict {
					t.Fatal(again, err)
				}
				sent := e.Codex.Sent()
				if _, err := e.connector().CreateHandoff(ctx, creating("other")); err != domain.ErrBusy || e.Codex.Sent() != sent {
					t.Fatal(err, e.Codex.Sent())
				}
				e.Codex.ObserveFails = false
				e.Codex.End("late", task.Completed, "done")
				e.created("other")
			})
		}
	}
}
