package codex

import (
	"bufio"
	"context"
	"net"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The end may be reported while the client is idle and the vendor's history can
// still list the turn as running: no control of it is sent then.
func TestSourceOnlyControlOfATurnSeenToEndIsRefused(t *testing.T) {
	for _, action := range []task.Action{task.Message, task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			c, f := newCancelFixture(t)
			told := false
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if told || q.method != "project/list" {
					return nil
				}
				told = true
				return sendEvent(conn, "turn/completed", turnParams("turn-exact", "completed"))
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !told {
				t.Fatal(told, err)
			}
			d := messageDispatch(c.selection, "after-end")
			if action == task.Cancel {
				d = cancelDispatch(c.selection, "after-end")
			}
			r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { t.Error("ended turn lineage"); return nil })
			if err != nil || r.State != task.Rejected || r.Code != "CODEX_ACTIVE_TURN_REQUIRED" || len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != 0 {
				t.Fatalf("control of an ended turn: %+v %v", r, err)
			}
			if err := c.Close(context.Background()); err != nil || c.Ended() != completeRef() {
				t.Fatal("a closed client lost the end it was told", c.Ended(), err)
			}
		})
	}
}
