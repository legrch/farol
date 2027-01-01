//go:build darwin || linux

package engine

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// An engine that ends with work under way, by the desktop's Quit or a kill: a
// task at work and a running tunnel. The tunnel's process does not outlive it and
// the next run neither starts it again nor knows how the task ended. A killed
// edit is in the edit scenarios.
func TestWorkUnderWayEndsUnknownAndIsNeverRepeated(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *engine){
		"a graceful stop": func(t *testing.T, e *engine) { e.stop(t) },
		"a kill":          func(t *testing.T, e *engine) { e.kill(t) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			e.approve(fx.workspace, "read")
			e.signsIn()
			e.ok("task.registry.open", wire.Empty{}, "open-tasks")
			client := fx.standIn(t)
			e.push(client, false)
			e.choose(client)
			e.connects("connect")
			listens := fx.runs(t)[0]
			left := e.works("left")

			end(t, e)
			gone(t, listens)

			next := fx.start(t)
			next.ok("task.registry.open", wire.Empty{}, "open-tasks-again")
			if task := next.tasks()[left.TaskId]; task.Lifecycle != "outcome_unknown" {
				t.Fatalf("the task that was at work: %+v", task)
			}
			if seen := next.observe(wire.ComputerTunnelObserve{}); seen.State.Running {
				t.Fatalf("a tunnel runs in the next run: %+v", seen.State)
			}
		})
	}
}
