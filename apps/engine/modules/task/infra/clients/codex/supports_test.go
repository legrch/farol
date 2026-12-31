package codex

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRestrictedSelectionDoesNotLaunch(t *testing.T) {
	for _, sandbox := range []string{"read-only", "workspace-write"} {
		c, f := newFixture(t)
		c.selection.FullShell, c.selection.Sandbox = false, sandbox
		f.selection = c.selection
		c.followup = followupQualification(c.selection)
		c.message = messageQualification(c.selection)
		ctx := context.Background()
		if caps, err := c.Supports(ctx, c.selection.Binding); err != domain.ErrUnsupported || caps != (task.Capabilities{}) {
			t.Fatal(caps, err)
		}
		create := dispatch(c.selection, "create")
		follow := followupDispatch(c.selection, "continue")
		message := followupDispatch(c.selection, "steer")
		message.Intent.Action = task.Message
		for _, request := range []client.Dispatch{create, follow, message} {
			r, _ := c.Dispatch(ctx, request, func(task.Reference) error { t.Fatal("unexpected progress"); return nil })
			if r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || f.launches.Load() != 0 || f.checks.Load() != 0 {
				t.Fatal(sandbox, request.Intent.Action, r, f.launches.Load(), f.checks.Load())
			}
		}
	}
}
