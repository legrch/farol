package codex

import (
	"context"
	"strconv"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A refusal before the write ran nothing and settles the operation: left
// unsettled, it fences the task and a turn that just ended is never shown.
func TestSourceOnlyRefusalBeforeWriteSettlesInJournal(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Message, task.Continue, task.Cancel} {
		t.Run(string(action), func(t *testing.T) {
			c, f := newFixture(t)
			c.followup, c.interrupt = followupQualification(c.selection), interruptQualification(c.selection)
			status := "inProgress"
			f.handle = func(q fixtureRequest) (any, bool) {
				v, drop := f.response(q)
				if q.method == "thread/turns/list" {
					v.(map[string]any)["data"].([]any)[0].(map[string]any)["status"] = status
				}
				return v, drop
			}
			open, _ := journaledTask(t, c)
			service, route := open(1, "farol-turn")
			ctx := context.Background()
			if action == task.Create {
				for n := range maxOperations {
					c.used[strconv.Itoa(n)] = [32]byte{}
				}
			}
			created, err := service.Apply(ctx, journaledCreate(c))
			if err != nil {
				t.Fatal(err)
			}
			receipt, code, mutations := created, "CODEX_OPERATION_CAPACITY", 0
			ended := task.Refused
			if action != task.Create {
				if receipt.State != task.Known {
					t.Fatal(receipt)
				}
				mutations, ended, status = 2, task.Completed, "completed"
			}
			switch action {
			case task.Message:
				// The turn ended just before the message.
				sent, err := service.Apply(ctx, capabilityport.HandoffEffect{
					Action:      task.Message,
					OperationID: "steer",
					TaskID:      "task-exact",
					Message:     "bounded steer",
					DispatchID:  "create",
				})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = sent, "CODEX_ACTIVE_TURN_REQUIRED"
			case task.Cancel:
				stopped, err := service.Apply(ctx, capabilityport.HandoffEffect{
					Action:      task.Cancel,
					OperationID: "stop",
					TaskID:      "task-exact",
					DispatchID:  "create",
					Expected:    completeRef(),
				})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = stopped, "CODEX_ACTIVE_TURN_REQUIRED"
			case task.Continue:
				if seen, err := observed(ctx, route, c, "task-exact"); err != nil || seen.Lifecycle() != task.Completed {
					t.Fatal(seen, err)
				}
				status = "inProgress"
				service, route = open(2, "follow-turn")
				sent, err := service.Apply(ctx, capabilityport.HandoffEffect{
					Action:      task.Continue,
					OperationID: "follow",
					TaskID:      "task-exact",
					Message:     "bounded follow-up",
					DispatchID:  "create",
				})
				if err != nil {
					t.Fatal(err)
				}
				receipt, code = sent, "CODEX_COMPLETED_PARENT_REQUIRED"
				status = "completed"
			}
			if receipt != (task.Receipt{
				State: task.Rejected,
				Code:  code,
			}) {
				t.Fatalf("refusal did not settle: %+v", receipt)
			}
			snapshot, err := route.FindTask(ctx, "task-exact")
			if err != nil || snapshot.Pending != "" {
				t.Fatal("refused operation left pending", snapshot, err)
			}
			seen, err := observed(ctx, route, c, "task-exact")
			if err != nil || seen.Lifecycle() != ended {
				t.Fatal("end of the task hidden", seen, err)
			}
			if len(f.seen("thread/start"))+len(f.seen("turn/start"))+len(f.seen("turn/steer"))+len(f.seen("turn/interrupt")) != mutations {
				t.Fatal("refused operation reached the provider")
			}
		})
	}
}
